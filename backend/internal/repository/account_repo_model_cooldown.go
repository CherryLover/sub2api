package repository

import (
	"context"
	"encoding/json"
	"strings"
	"time"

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
WHERE id = $4 AND deleted_at IS NULL`

func (r *accountRepository) SetModelCooldown(ctx context.Context, id int64, cooldown service.ModelCooldown) error {
	if strings.TrimSpace(cooldown.Scope) == "" {
		return nil
	}
	now := time.Now().UTC()
	entry, err := json.Marshal(cooldown.Entry(now))
	if err != nil {
		return err
	}
	event, err := json.Marshal(cooldown.Event(now))
	if err != nil {
		return err
	}
	client := clientFromContext(ctx, r.client)
	result, err := client.ExecContext(ctx, setModelCooldownSQL, cooldown.Scope, entry, event, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return service.ErrAccountNotFound
	}
	if err := enqueueSchedulerOutbox(ctx, r.sql, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		logger.LegacyPrintf("repository.account", "[SchedulerOutbox] enqueue model cooldown failed: account=%d err=%v", id, err)
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}
