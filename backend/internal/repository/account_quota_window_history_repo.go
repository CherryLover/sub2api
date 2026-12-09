package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var (
	_ service.AccountQuotaWindowHistoryStore        = (*usageLogRepository)(nil)
	_ service.AccountQuotaWindowHistorySettlerStore = (*usageCleanupRepository)(nil)
)

const (
	defaultQuotaWindowActiveQueryLimit  = 500
	defaultQuotaWindowHistoryQueryLimit = 30
)

func (r *usageLogRepository) UpsertAccountQuotaWindowObservation(ctx context.Context, obs service.AccountQuotaWindowObservation) error {
	if r == nil || r.sql == nil {
		return nil
	}
	return upsertAccountQuotaWindowObservation(ctx, r.sql, obs)
}

func (r *usageLogRepository) UpdateAccountQuotaWindowSnapshot(ctx context.Context, update service.AccountQuotaWindowSnapshotUpdate) error {
	if r == nil || r.sql == nil {
		return nil
	}
	return updateAccountQuotaWindowSnapshot(ctx, r.sql, update)
}

func (r *usageLogRepository) ListActiveQuotaWindowHistory(ctx context.Context, limit int) ([]service.AccountQuotaWindowHistoryRecord, error) {
	if r == nil || r.sql == nil {
		return []service.AccountQuotaWindowHistoryRecord{}, nil
	}
	return listActiveQuotaWindowHistory(ctx, r.sql, limit)
}

func (r *usageLogRepository) ListAccountQuotaWindowHistory(ctx context.Context, accountID int64, windowType string, limit int) ([]service.AccountQuotaWindowHistoryRecord, error) {
	if r == nil || r.sql == nil {
		return []service.AccountQuotaWindowHistoryRecord{}, nil
	}
	return listAccountQuotaWindowHistory(ctx, r.sql, accountID, windowType, limit)
}

func (r *usageLogRepository) GetAccountWindowModelBreakdown(ctx context.Context, accountID int64, startTime, endTime time.Time) ([]service.AccountQuotaWindowModelBreakdown, error) {
	if r == nil || r.sql == nil {
		return []service.AccountQuotaWindowModelBreakdown{}, nil
	}
	return getAccountWindowModelBreakdown(ctx, r.sql, accountID, startTime, endTime)
}

func (r *usageCleanupRepository) ListActiveQuotaWindowHistory(ctx context.Context, limit int) ([]service.AccountQuotaWindowHistoryRecord, error) {
	if r == nil || r.sql == nil {
		return []service.AccountQuotaWindowHistoryRecord{}, nil
	}
	return listActiveQuotaWindowHistory(ctx, r.sql, limit)
}

func (r *usageCleanupRepository) GetAccountWindowModelBreakdown(ctx context.Context, accountID int64, startTime, endTime time.Time) ([]service.AccountQuotaWindowModelBreakdown, error) {
	if r == nil || r.sql == nil {
		return []service.AccountQuotaWindowModelBreakdown{}, nil
	}
	return getAccountWindowModelBreakdown(ctx, r.sql, accountID, startTime, endTime)
}

func (r *usageCleanupRepository) UpdateAccountQuotaWindowSnapshot(ctx context.Context, update service.AccountQuotaWindowSnapshotUpdate) error {
	if r == nil || r.sql == nil {
		return nil
	}
	return updateAccountQuotaWindowSnapshot(ctx, r.sql, update)
}

func upsertAccountQuotaWindowObservation(ctx context.Context, sqlq sqlExecutor, obs service.AccountQuotaWindowObservation) error {
	if sqlq == nil || obs.AccountID <= 0 || obs.WindowEnd.IsZero() {
		return nil
	}
	query := `
		INSERT INTO account_quota_window_history (
			account_id,
			platform,
			window_type,
			window_start,
			window_end,
			peak_utilization,
			last_utilization,
			pause_triggered,
			status,
			created_at,
			updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'active', NOW(), NOW())
		ON CONFLICT (account_id, window_type, window_end) DO UPDATE SET
			peak_utilization = GREATEST(account_quota_window_history.peak_utilization, EXCLUDED.peak_utilization),
			last_utilization = EXCLUDED.last_utilization,
			pause_triggered = account_quota_window_history.pause_triggered OR EXCLUDED.pause_triggered,
			updated_at = NOW()
		WHERE account_quota_window_history.status = 'active'
	`
	_, err := sqlq.ExecContext(
		ctx,
		query,
		obs.AccountID,
		strings.ToLower(strings.TrimSpace(obs.Platform)),
		strings.ToLower(strings.TrimSpace(obs.WindowType)),
		obs.WindowStart.UTC(),
		obs.WindowEnd.UTC(),
		obs.Utilization,
		obs.Utilization,
		obs.PauseTriggered,
	)
	return err
}

func updateAccountQuotaWindowSnapshot(ctx context.Context, sqlq sqlExecutor, update service.AccountQuotaWindowSnapshotUpdate) error {
	if sqlq == nil || update.ID <= 0 {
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

	var query string
	if update.Settle {
		query = `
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
				status = 'settled',
				settled_at = COALESCE(settled_at, NOW()),
				updated_at = NOW()
			WHERE id = $10 AND status = 'active'
		`
	} else {
		query = `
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
				updated_at = NOW()
			WHERE id = $10 AND status = 'active'
		`
	}

	_, err = sqlq.ExecContext(
		ctx,
		query,
		update.TotalRequests,
		update.TotalTokens,
		update.InputTokens,
		update.OutputTokens,
		update.CacheReadTokens,
		update.CacheCreationTokens,
		update.TotalCost,
		update.TotalUserCost,
		string(breakdownJSON),
		update.ID,
	)
	return err
}

func listActiveQuotaWindowHistory(ctx context.Context, sqlq sqlExecutor, limit int) (results []service.AccountQuotaWindowHistoryRecord, err error) {
	if sqlq == nil {
		return []service.AccountQuotaWindowHistoryRecord{}, nil
	}
	if limit <= 0 {
		limit = defaultQuotaWindowActiveQueryLimit
	}
	query := `
		SELECT
			id,
			account_id,
			platform,
			window_type,
			window_start,
			window_end,
			peak_utilization,
			last_utilization,
			pause_triggered,
			total_requests,
			total_tokens,
			input_tokens,
			output_tokens,
			cache_read_tokens,
			cache_creation_tokens,
			total_cost,
			total_user_cost,
			model_breakdown,
			status,
			settled_at,
			created_at,
			updated_at
		FROM account_quota_window_history
		WHERE status = 'active'
		ORDER BY window_end ASC, id ASC
		LIMIT $1
	`
	rows, err := sqlq.QueryContext(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
			results = nil
		}
	}()
	return scanAccountQuotaWindowHistoryRows(rows)
}

func listAccountQuotaWindowHistory(ctx context.Context, sqlq sqlExecutor, accountID int64, windowType string, limit int) (results []service.AccountQuotaWindowHistoryRecord, err error) {
	if sqlq == nil || accountID <= 0 {
		return []service.AccountQuotaWindowHistoryRecord{}, nil
	}
	if limit <= 0 {
		limit = defaultQuotaWindowHistoryQueryLimit
	}
	trimmedWindowType := strings.ToLower(strings.TrimSpace(windowType))

	var sb strings.Builder
	_, _ = sb.WriteString(`
		SELECT
			id,
			account_id,
			platform,
			window_type,
			window_start,
			window_end,
			peak_utilization,
			last_utilization,
			pause_triggered,
			total_requests,
			total_tokens,
			input_tokens,
			output_tokens,
			cache_read_tokens,
			cache_creation_tokens,
			total_cost,
			total_user_cost,
			model_breakdown,
			status,
			settled_at,
			created_at,
			updated_at
		FROM account_quota_window_history
		WHERE account_id = $1`)

	args := make([]any, 0, 3)
	args = append(args, accountID)
	if trimmedWindowType != "" {
		_, _ = sb.WriteString(" AND window_type = $2 ORDER BY window_end DESC, id DESC LIMIT $3")
		args = append(args, trimmedWindowType, limit)
	} else {
		_, _ = sb.WriteString(" ORDER BY window_end DESC, id DESC LIMIT $2")
		args = append(args, limit)
	}

	rows, err := sqlq.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
			results = nil
		}
	}()
	return scanAccountQuotaWindowHistoryRows(rows)
}

func scanAccountQuotaWindowHistoryRows(rows *sql.Rows) ([]service.AccountQuotaWindowHistoryRecord, error) {
	results := make([]service.AccountQuotaWindowHistoryRecord, 0)
	for rows.Next() {
		var (
			rec           service.AccountQuotaWindowHistoryRecord
			breakdownRaw  []byte
			settledAtNull sql.NullTime
		)
		if err := rows.Scan(
			&rec.ID,
			&rec.AccountID,
			&rec.Platform,
			&rec.WindowType,
			&rec.WindowStart,
			&rec.WindowEnd,
			&rec.PeakUtilization,
			&rec.LastUtilization,
			&rec.PauseTriggered,
			&rec.TotalRequests,
			&rec.TotalTokens,
			&rec.InputTokens,
			&rec.OutputTokens,
			&rec.CacheReadTokens,
			&rec.CacheCreationTokens,
			&rec.TotalCost,
			&rec.TotalUserCost,
			&breakdownRaw,
			&rec.Status,
			&settledAtNull,
			&rec.CreatedAt,
			&rec.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if len(breakdownRaw) > 0 {
			if err := json.Unmarshal(breakdownRaw, &rec.ModelBreakdown); err != nil {
				return nil, fmt.Errorf("unmarshal model_breakdown: %w", err)
			}
		}
		if rec.ModelBreakdown == nil {
			rec.ModelBreakdown = []service.AccountQuotaWindowModelBreakdown{}
		}
		if settledAtNull.Valid {
			ts := settledAtNull.Time.UTC()
			rec.SettledAt = &ts
		}
		results = append(results, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func getAccountWindowModelBreakdown(ctx context.Context, sqlq sqlExecutor, accountID int64, startTime, endTime time.Time) (results []service.AccountQuotaWindowModelBreakdown, err error) {
	if sqlq == nil || accountID <= 0 || !endTime.After(startTime) {
		return []service.AccountQuotaWindowModelBreakdown{}, nil
	}
	query := `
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
		GROUP BY COALESCE(NULLIF(TRIM(requested_model), ''), model), COALESCE(upstream_model, '')
		ORDER BY total_tokens DESC, requests DESC, model ASC
	`
	rows, err := sqlq.QueryContext(ctx, query, accountID, startTime.UTC(), endTime.UTC())
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			err = closeErr
			results = nil
		}
	}()

	results = make([]service.AccountQuotaWindowModelBreakdown, 0, 8)
	for rows.Next() {
		var item service.AccountQuotaWindowModelBreakdown
		if scanErr := rows.Scan(
			&item.Model,
			&item.UpstreamModel,
			&item.Requests,
			&item.TotalTokens,
			&item.InputTokens,
			&item.OutputTokens,
			&item.CacheReadTokens,
			&item.CacheCreationTokens,
			&item.Cost,
			&item.UserCost,
		); scanErr != nil {
			return nil, scanErr
		}
		results = append(results, item)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return results, nil
}
