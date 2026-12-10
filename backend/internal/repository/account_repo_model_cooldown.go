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
// 模型级冷却写入：model_rate_limits[scope] + last_cooldown_event + model_throttle_last
// 一条 UPDATE 落库
// ----------------------------------------------------------------------------
// 与 SetModelRateLimit 的区别只在 payload：这里写完整冷却记录（状态码、冷却时长、上游建议
// 等待、是否采用、来源、报错摘要）。
//
//	单调守卫通过   model_rate_limits[scope] = entry；last_cooldown_event = event
//	单调守卫拒绝   以上两项不动（不缩短更长的旧冷却）
//	任何情况       model_throttle_last[scope] = entry，并剪掉 rate_limited_at 早于 24h 的条目
//
// 所有 key 在同一条 UPDATE 里更新，读者永远看不到"冷却写了、事件没写"的中间态。
// RETURNING 读出写后的截止时间：等于本次 until 即已写入，否则就是被保留的那条。
// ============================================================================

// activeModelCooldownSQLPredicate 匹配"至少一个模型正在冷却"的账号（账号列表 rate_limited 筛选）。
// rate_limit_reset_at 统一以 UTC RFC3339（...Z）落库，可直接与同格式的当前时间做文本比较。
const activeModelCooldownSQLPredicate = `EXISTS (
	SELECT 1 FROM jsonb_each(CASE WHEN jsonb_typeof(extra->'model_rate_limits') = 'object'
		THEN extra->'model_rate_limits' ELSE '{}'::jsonb END) AS mrl(scope, entry)
	WHERE jsonb_typeof(mrl.entry) = 'object'
		AND mrl.entry->>'rate_limit_reset_at' > to_char(NOW() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
)`

// setModelCooldownSQL 参数：$1 scope、$2 entry、$3 event、$4 id、$5 until（UTC RFC3339）、
// $6 model_throttle_last 剪枝下限（UTC RFC3339）。rate_limit_reset_at / rate_limited_at
// 统一以 UTC RFC3339（...Z）落库，文本比较即时间比较。
// extra 可能是 SQL NULL 或 JSON null / 非对象：统一当作 {} 处理，避免 jsonb_set 报错。
const setModelCooldownSQL = `UPDATE accounts SET
	extra = CASE
		WHEN COALESCE(extra #>> ARRAY['model_rate_limits', $1::text, 'rate_limit_reset_at'], '') <= $5::text THEN
			jsonb_set(
				jsonb_set(
					jsonb_set(
						CASE WHEN jsonb_typeof(extra) = 'object' THEN extra ELSE '{}'::jsonb END,
						'{model_rate_limits}'::text[],
						CASE WHEN jsonb_typeof(extra->'model_rate_limits') = 'object' THEN extra->'model_rate_limits' ELSE '{}'::jsonb END,
						true
					),
					ARRAY['model_rate_limits', $1::text],
					$2::jsonb,
					true
				),
				'{last_cooldown_event}'::text[],
				$3::jsonb,
				true
			)
		ELSE CASE WHEN jsonb_typeof(extra) = 'object' THEN extra ELSE '{}'::jsonb END
	END || jsonb_build_object('model_throttle_last',
		COALESCE((
			SELECT jsonb_object_agg(mtl.scope, mtl.entry)
			FROM jsonb_each(CASE WHEN jsonb_typeof(extra->'model_throttle_last') = 'object'
				THEN extra->'model_throttle_last' ELSE '{}'::jsonb END) AS mtl(scope, entry)
			WHERE mtl.scope <> $1::text
				AND jsonb_typeof(mtl.entry) = 'object'
				AND COALESCE(mtl.entry->>'rate_limited_at', '') >= $6::text
		), '{}'::jsonb) || jsonb_build_object($1::text, $2::jsonb)
	),
	updated_at = NOW()
WHERE id = $4 AND deleted_at IS NULL
RETURNING COALESCE(extra #>> ARRAY['model_rate_limits', $1::text, 'rate_limit_reset_at'], '')`

// SetModelCooldown 单调写入：库里同 scope 已有更晚（且因此未到期）的截止时间时不改冷却，
// 返回 kept=被保留的截止时间；节流事件（model_throttle_last）无论如何都会记录。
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
	cutoff := now.Add(-service.ModelThrottleLastRetention).Format(time.RFC3339)
	client := clientFromContext(ctx, r.client)
	var effective string
	args := []any{cooldown.Scope, entry, event, id, until, cutoff}
	if err := scanSingleRow(ctx, client, setModelCooldownSQL, args, &effective); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrAccountNotFound
		}
		return nil, err
	}
	if effective != until {
		// 守卫保留了更长的旧冷却：只多记了 model_throttle_last，调度状态没变，不推调度。
		if kept, err := time.Parse(time.RFC3339, strings.TrimSpace(effective)); err == nil {
			return &kept, nil
		}
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue model cooldown failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil, nil
}

// readModelCooldownResetSQL 在 SetModelRateLimit 的单调守卫拒绝写入时读出被保留的那条截止时间。
const readModelCooldownResetSQL = `SELECT COALESCE(extra #>> ARRAY['model_rate_limits', $1, 'rate_limit_reset_at'], '')
FROM accounts WHERE id = $2 AND deleted_at IS NULL`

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
