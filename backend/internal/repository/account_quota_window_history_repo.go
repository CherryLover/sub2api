package repository

// =============================================================================
// account_quota_window_history 仓储
// -----------------------------------------------------------------------------
// 唯一真相源：一期窗口一行，(account_id, window_type, window_end) 唯一。
// 写入侧幂等：观测按 window_end±容忍度命中同一期；封存后的行永不被改写。
// usage_logs 聚合命中 idx_usage_logs_account_created_at (account_id, created_at)。
// =============================================================================

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type accountQuotaWindowHistoryRepository struct {
	sql sqlExecutor
}

// NewAccountQuotaWindowHistoryRepository 创建周期额度历史仓储。
func NewAccountQuotaWindowHistoryRepository(sqlDB *sql.DB) service.AccountQuotaWindowHistoryRepository {
	return newAccountQuotaWindowHistoryRepositoryWithSQL(sqlDB)
}

func newAccountQuotaWindowHistoryRepositoryWithSQL(sqlq sqlExecutor) *accountQuotaWindowHistoryRepository {
	return &accountQuotaWindowHistoryRepository{sql: sqlq}
}

const quotaWindowHistoryColumns = `
	id, account_id, platform, window_type, window_start, window_end,
	peak_utilization, last_utilization, pause_triggered,
	total_requests, total_tokens, input_tokens, output_tokens,
	cache_read_tokens, cache_creation_tokens, total_cost, total_user_cost,
	model_breakdown, status, settled_at, created_at, updated_at`

// upsertQuotaWindowObservationSQL：
//
//	nearest  —— 同账号同窗口类型、window_end 落在 [$8, $9] 容忍区间内最接近的一行（含已封存）
//	touched  —— 命中且仍为 active 时刷新峰值/最新水位/停调标记；命中已封存行则什么也不做
//	INSERT   —— 容忍区间内无任何行时新建；ON CONFLICT 兜底跨实例并发插入同一 window_end
const upsertQuotaWindowObservationSQL = `
	WITH nearest AS (
		SELECT id
		FROM account_quota_window_history
		WHERE account_id = $1::bigint
			AND window_type = $3::varchar
			AND window_end BETWEEN $8::timestamptz AND $9::timestamptz
		ORDER BY ABS(EXTRACT(EPOCH FROM (window_end - $5::timestamptz))) ASC, id ASC
		LIMIT 1
	), touched AS (
		UPDATE account_quota_window_history AS h
		SET peak_utilization = GREATEST(h.peak_utilization, $6::double precision),
			last_utilization = $6::double precision,
			pause_triggered = h.pause_triggered OR $7::boolean,
			updated_at = NOW()
		FROM nearest
		WHERE h.id = nearest.id AND h.status = 'active'
	)
	INSERT INTO account_quota_window_history (
		account_id, platform, window_type, window_start, window_end,
		peak_utilization, last_utilization, pause_triggered, status, created_at, updated_at
	)
	SELECT $1::bigint, $2::varchar, $3::varchar, $4::timestamptz, $5::timestamptz,
		$6::double precision, $6::double precision, $7::boolean, 'active', NOW(), NOW()
	WHERE NOT EXISTS (SELECT 1 FROM nearest)
	ON CONFLICT (account_id, window_type, window_end) DO UPDATE SET
		peak_utilization = GREATEST(account_quota_window_history.peak_utilization, EXCLUDED.peak_utilization),
		last_utilization = EXCLUDED.last_utilization,
		pause_triggered = account_quota_window_history.pause_triggered OR EXCLUDED.pause_triggered,
		updated_at = NOW()
	WHERE account_quota_window_history.status = 'active'`

const updateQuotaWindowSnapshotSQL = `
	UPDATE account_quota_window_history
	SET total_requests = $1,
		total_tokens = $2,
		input_tokens = $3,
		output_tokens = $4,
		cache_read_tokens = $5,
		cache_creation_tokens = $6,
		total_cost = $7,
		total_user_cost = $8,
		model_breakdown = $9::jsonb,
		status = CASE WHEN $10::boolean THEN 'settled' ELSE status END,
		settled_at = CASE WHEN $10::boolean THEN COALESCE(settled_at, NOW()) ELSE settled_at END,
		updated_at = NOW()
	WHERE id = $11 AND status = 'active'`

// listDueQuotaWindowHistorySQL 只扫已到期的 active 行，命中部分索引
// idx_account_quota_window_history_active (status, window_end) WHERE status = 'active'；
// (window_end, id) 键集游标保证封存失败的行不会挡住后面的记录。
const listDueQuotaWindowHistorySQL = `
	SELECT` + quotaWindowHistoryColumns + `
	FROM account_quota_window_history
	WHERE status = 'active' AND window_end <= $1::timestamptz
	  AND (window_end, id) > ($2::timestamptz, $3::bigint)
	ORDER BY window_end ASC, id ASC
	LIMIT $4`

const listAccountQuotaWindowHistorySQL = `
	SELECT` + quotaWindowHistoryColumns + `
	FROM account_quota_window_history
	WHERE account_id = $1 AND ($2::text = '' OR window_type = $2::text)
	ORDER BY window_end DESC, id DESC
	LIMIT $3`

const accountWindowModelBreakdownSQL = `
	SELECT
		COALESCE(NULLIF(TRIM(requested_model), ''), model) AS model,
		COALESCE(upstream_model, '') AS upstream_model,
		COUNT(*)::bigint AS requests,
		COALESCE(SUM(COALESCE(input_tokens, 0)::bigint + COALESCE(output_tokens, 0)::bigint + COALESCE(cache_read_tokens, 0)::bigint + COALESCE(cache_creation_tokens, 0)::bigint), 0)::bigint AS total_tokens,
		COALESCE(SUM(COALESCE(input_tokens, 0)::bigint), 0)::bigint AS input_tokens,
		COALESCE(SUM(COALESCE(output_tokens, 0)::bigint), 0)::bigint AS output_tokens,
		COALESCE(SUM(COALESCE(cache_read_tokens, 0)::bigint), 0)::bigint AS cache_read_tokens,
		COALESCE(SUM(COALESCE(cache_creation_tokens, 0)::bigint), 0)::bigint AS cache_creation_tokens,
		COALESCE(SUM(COALESCE(account_stats_cost, total_cost) * COALESCE(account_rate_multiplier, 1)), 0) AS cost,
		COALESCE(SUM(actual_cost), 0) AS user_cost
	FROM usage_logs
	WHERE account_id = $1 AND created_at >= $2 AND created_at < $3
	GROUP BY 1, 2
	ORDER BY total_tokens DESC, requests DESC, model ASC`

func (r *accountQuotaWindowHistoryRepository) UpsertAccountQuotaWindowObservation(ctx context.Context, obs service.AccountQuotaWindowObservation) error {
	if obs.AccountID <= 0 || obs.WindowEnd.IsZero() {
		return nil
	}
	windowEnd := obs.WindowEnd.UTC()
	_, err := r.sql.ExecContext(ctx, upsertQuotaWindowObservationSQL,
		obs.AccountID,
		strings.ToLower(strings.TrimSpace(obs.Platform)),
		strings.ToLower(strings.TrimSpace(obs.WindowType)),
		obs.WindowStart.UTC(),
		windowEnd,
		obs.Utilization,
		obs.PauseTriggered,
		windowEnd.Add(-service.QuotaWindowAnchorTolerance),
		windowEnd.Add(service.QuotaWindowAnchorTolerance),
	)
	return err
}

func (r *accountQuotaWindowHistoryRepository) UpdateAccountQuotaWindowSnapshot(ctx context.Context, update service.AccountQuotaWindowSnapshotUpdate) error {
	if update.ID <= 0 {
		return nil
	}
	breakdown := update.ModelBreakdown
	if breakdown == nil {
		breakdown = []service.AccountQuotaWindowModelBreakdown{}
	}
	breakdownJSON, err := json.Marshal(breakdown)
	if err != nil {
		return fmt.Errorf("marshal model_breakdown: %w", err)
	}
	t := update.Totals
	_, err = r.sql.ExecContext(ctx, updateQuotaWindowSnapshotSQL,
		t.TotalRequests, t.TotalTokens, t.InputTokens, t.OutputTokens,
		t.CacheReadTokens, t.CacheCreationTokens, t.TotalCost, t.TotalUserCost,
		string(breakdownJSON), update.Settle, update.ID,
	)
	return err
}

func (r *accountQuotaWindowHistoryRepository) ListDueQuotaWindowHistory(ctx context.Context, dueBefore time.Time, after service.QuotaWindowCursor, limit int) ([]service.AccountQuotaWindowHistoryRecord, error) {
	if limit <= 0 {
		return []service.AccountQuotaWindowHistoryRecord{}, nil
	}
	return r.queryHistory(ctx, listDueQuotaWindowHistorySQL, dueBefore.UTC(), after.WindowEnd.UTC(), after.ID, limit)
}

func (r *accountQuotaWindowHistoryRepository) ListAccountQuotaWindowHistory(ctx context.Context, accountID int64, windowType string, limit int) ([]service.AccountQuotaWindowHistoryRecord, error) {
	if accountID <= 0 || limit <= 0 {
		return []service.AccountQuotaWindowHistoryRecord{}, nil
	}
	normalized := strings.ToLower(strings.TrimSpace(windowType))
	return r.queryHistory(ctx, listAccountQuotaWindowHistorySQL, accountID, normalized, limit)
}

func (r *accountQuotaWindowHistoryRepository) GetAccountWindowModelBreakdown(ctx context.Context, accountID int64, startTime, endTime time.Time) (results []service.AccountQuotaWindowModelBreakdown, err error) {
	if accountID <= 0 || !endTime.After(startTime) {
		return []service.AccountQuotaWindowModelBreakdown{}, nil
	}
	rows, err := r.sql.QueryContext(ctx, accountWindowModelBreakdownSQL, accountID, startTime.UTC(), endTime.UTC())
	if err != nil {
		return nil, err
	}
	defer closeQuotaWindowRows(rows, &err)
	results = make([]service.AccountQuotaWindowModelBreakdown, 0, 8)
	for rows.Next() {
		var item service.AccountQuotaWindowModelBreakdown
		if err = rows.Scan(
			&item.Model, &item.UpstreamModel, &item.Requests, &item.TotalTokens,
			&item.InputTokens, &item.OutputTokens, &item.CacheReadTokens, &item.CacheCreationTokens,
			&item.Cost, &item.UserCost,
		); err != nil {
			return nil, err
		}
		results = append(results, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func (r *accountQuotaWindowHistoryRepository) queryHistory(ctx context.Context, query string, args ...any) (results []service.AccountQuotaWindowHistoryRecord, err error) {
	rows, err := r.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer closeQuotaWindowRows(rows, &err)
	results = make([]service.AccountQuotaWindowHistoryRecord, 0)
	for rows.Next() {
		rec, scanErr := scanQuotaWindowHistoryRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		results = append(results, rec)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func scanQuotaWindowHistoryRow(rows *sql.Rows) (service.AccountQuotaWindowHistoryRecord, error) {
	var (
		rec          service.AccountQuotaWindowHistoryRecord
		breakdownRaw []byte
		settledAt    sql.NullTime
	)
	if err := rows.Scan(
		&rec.ID, &rec.AccountID, &rec.Platform, &rec.WindowType, &rec.WindowStart, &rec.WindowEnd,
		&rec.PeakUtilization, &rec.LastUtilization, &rec.PauseTriggered,
		&rec.TotalRequests, &rec.TotalTokens, &rec.InputTokens, &rec.OutputTokens,
		&rec.CacheReadTokens, &rec.CacheCreationTokens, &rec.TotalCost, &rec.TotalUserCost,
		&breakdownRaw, &rec.Status, &settledAt, &rec.CreatedAt, &rec.UpdatedAt,
	); err != nil {
		return rec, err
	}
	if len(breakdownRaw) > 0 {
		if err := json.Unmarshal(breakdownRaw, &rec.ModelBreakdown); err != nil {
			return rec, fmt.Errorf("unmarshal model_breakdown: %w", err)
		}
	}
	if rec.ModelBreakdown == nil {
		rec.ModelBreakdown = []service.AccountQuotaWindowModelBreakdown{}
	}
	if settledAt.Valid {
		ts := settledAt.Time.UTC()
		rec.SettledAt = &ts
	}
	return rec, nil
}

// closeQuotaWindowRows 关闭结果集；仅在主流程无错误时把关闭错误回传给调用方。
func closeQuotaWindowRows(rows *sql.Rows, errp *error) {
	if closeErr := rows.Close(); closeErr != nil && *errp == nil {
		*errp = closeErr
	}
}
