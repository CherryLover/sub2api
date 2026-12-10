package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// ============================================================================
// 模型级冷却写入：model_rate_limits[scope] + last_cooldown_event 一条 UPDATE 落库
// ----------------------------------------------------------------------------
// 与 SetModelRateLimit 的区别只在 payload：这里写完整冷却记录（状态码、上游等待、
// 来源、报错摘要），并同步刷新 last_cooldown_event（过期后仍保留，供前端展示最近一次）。
// 两个 key 在同一条 jsonb_set 链里更新，读者永远看不到"冷却写了、事件没写"的中间态。
// ============================================================================

// activeModelCooldownSQLPredicate 匹配"至少一个模型正在冷却"的账号（账号列表 rate_limited 筛选）。
// rate_limit_reset_at 统一以 UTC RFC3339（...Z）落库，可直接与同格式的当前时间做文本比较。
const activeModelCooldownSQLPredicate = `EXISTS (
	SELECT 1 FROM jsonb_each(CASE WHEN jsonb_typeof(extra->'model_rate_limits') = 'object'
		THEN extra->'model_rate_limits' ELSE '{}'::jsonb END) AS mrl(scope, entry)
	WHERE jsonb_typeof(mrl.entry) = 'object'
		AND mrl.entry->>'rate_limit_reset_at' > to_char(NOW() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
)`

const setModelCooldownSQL = `UPDATE accounts SET
	extra = jsonb_set(
		jsonb_set(
			jsonb_set(COALESCE(extra, '{}'::jsonb), '{model_rate_limits}'::text[], COALESCE(extra->'model_rate_limits', '{}'::jsonb), true),
			ARRAY['model_rate_limits', $1]::text[],
			$2::jsonb,
			true
		),
		'{last_cooldown_event}'::text[],
		$3::jsonb,
		true
	),
	updated_at = NOW()
WHERE id = $4 AND deleted_at IS NULL
	AND COALESCE(extra #>> ARRAY['model_rate_limits', $1, 'rate_limit_reset_at'], '') <= $5::text`

// readModelCooldownResetSQL 在单调守卫拒绝写入时读出被保留的那条截止时间。
const readModelCooldownResetSQL = `SELECT COALESCE(extra #>> ARRAY['model_rate_limits', $1, 'rate_limit_reset_at'], '')
FROM accounts WHERE id = $2 AND deleted_at IS NULL`

// SetModelCooldown 单调写入：库里同 scope 已有更晚（且因此未到期）的截止时间时不写，
// 返回 kept=被保留的截止时间，并刷新本实例调度快照（本地快照可能比库旧）。
// rate_limit_reset_at 统一以 UTC RFC3339（...Z）落库，文本比较即时间比较。
func (r *accountRepository) SetModelCooldown(ctx context.Context, id int64, cooldown service.ModelCooldown) (*time.Time, error) {
	if strings.TrimSpace(cooldown.Scope) == "" {
		return nil, nil
	}
	now := time.Now().UTC()
	entry, err := json.Marshal(cooldown.Entry(now))
	if err != nil {
		return nil, err
	}
	event, err := json.Marshal(cooldown.Event(now))
	if err != nil {
		return nil, err
	}
	until := cooldown.Until.UTC().Format(time.RFC3339)
	client := clientFromContext(ctx, r.client)
	result, err := client.ExecContext(ctx, setModelCooldownSQL, cooldown.Scope, entry, event, id, until)
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return r.keptModelCooldown(ctx, client, id, cooldown.Scope)
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue model cooldown failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil, nil
}

// keptModelCooldown 区分"账号不存在"与"被单调守卫拒绝"，后者返回保留的截止时间。
func (r *accountRepository) keptModelCooldown(ctx context.Context, client *dbent.Client, id int64, scope string) (*time.Time, error) {
	var raw string
	if err := scanSingleRow(ctx, client, readModelCooldownResetSQL, []any{scope, id}, &raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrAccountNotFound
		}
		return nil, err
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	kept, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return nil, nil
	}
	return &kept, nil
}
