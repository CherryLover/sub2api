package repository

// =============================================================================
// grok_quota_observations 仓储 —— 只追加的观测流水
// -----------------------------------------------------------------------------
// 写：一批一条多值 INSERT（13 列 × 200 行，远低于 65535 参数上限）。
// 读：动态拼 WHERE（只拼实际出现的条件，让计划器稳定命中 (account_id, observed_at) / (observed_at) 索引）。
// 删：按 observed_at 分批 DELETE，避免一次长事务锁住整表。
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

const (
	grokQuotaObservationInsertColumns = `account_id, model, observed_at, status_code,
	requests_limit, requests_remaining, tokens_limit, tokens_remaining,
	plan, request_tokens, headers, message, source`
	grokQuotaObservationColumnCount = 13

	grokQuotaObservationSelectColumns = `id, account_id, model, observed_at, status_code,
	requests_limit, requests_remaining, tokens_limit, tokens_remaining,
	COALESCE(plan, ''), request_tokens, headers, COALESCE(message, ''), source`

	deleteGrokQuotaObservationsBatchSQL = `
	DELETE FROM grok_quota_observations
	WHERE id IN (
		SELECT id FROM grok_quota_observations
		WHERE observed_at < $1
		ORDER BY observed_at
		LIMIT $2
	)`

	grokQuotaObservationMaxDeleteBatches = 1000
)

type grokQuotaObservationRepository struct {
	sql sqlExecutor
}

// NewGrokQuotaObservationRepository 创建 Grok 额度观测流水仓储。
func NewGrokQuotaObservationRepository(sqlDB *sql.DB) service.GrokQuotaObservationRepository {
	return newGrokQuotaObservationRepositoryWithSQL(sqlDB)
}

func newGrokQuotaObservationRepositoryWithSQL(sqlq sqlExecutor) *grokQuotaObservationRepository {
	return &grokQuotaObservationRepository{sql: sqlq}
}

// -----------------------------------------------------------------------------
// insert
// -----------------------------------------------------------------------------

func (r *grokQuotaObservationRepository) InsertGrokQuotaObservations(ctx context.Context, rows []service.GrokQuotaObservation) error {
	if len(rows) == 0 {
		return nil
	}
	query, args, err := buildGrokQuotaObservationInsert(rows)
	if err != nil {
		return err
	}
	_, err = r.sql.ExecContext(ctx, query, args...)
	return err
}

func buildGrokQuotaObservationInsert(rows []service.GrokQuotaObservation) (string, []any, error) {
	values := make([]string, 0, len(rows))
	args := make([]any, 0, len(rows)*grokQuotaObservationColumnCount)
	for _, row := range rows {
		rowArgs, err := grokQuotaObservationArgs(row)
		if err != nil {
			return "", nil, err
		}
		values = append(values, grokQuotaObservationPlaceholders(len(args)))
		args = append(args, rowArgs...)
	}
	query := "INSERT INTO grok_quota_observations (" + grokQuotaObservationInsertColumns + ") VALUES " + strings.Join(values, ", ")
	return query, args, nil
}

// grokQuotaObservationPlaceholders 生成一行的占位符，headers 列显式转 jsonb。
func grokQuotaObservationPlaceholders(offset int) string {
	parts := make([]string, grokQuotaObservationColumnCount)
	for i := range parts {
		parts[i] = fmt.Sprintf("$%d", offset+i+1)
	}
	parts[10] += "::jsonb"
	return "(" + strings.Join(parts, ", ") + ")"
}

func grokQuotaObservationArgs(row service.GrokQuotaObservation) ([]any, error) {
	headers := row.Headers
	if headers == nil {
		headers = map[string]string{}
	}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		return nil, fmt.Errorf("marshal grok quota observation headers: %w", err)
	}
	return []any{
		row.AccountID, row.Model, row.ObservedAt.UTC(), row.StatusCode,
		nullableInt64Arg(row.RequestsLimit), nullableInt64Arg(row.RequestsRemaining),
		nullableInt64Arg(row.TokensLimit), nullableInt64Arg(row.TokensRemaining),
		nullableStringArg(row.Plan), nullableInt64Arg(row.RequestTokens),
		string(headersJSON), nullableStringArg(row.Message), row.Source,
	}, nil
}

func nullableInt64Arg(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullableStringArg(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// -----------------------------------------------------------------------------
// list
// -----------------------------------------------------------------------------

func (r *grokQuotaObservationRepository) ListGrokQuotaObservations(ctx context.Context, filter service.GrokQuotaObservationFilter) ([]service.GrokQuotaObservation, error) {
	query, args := buildGrokQuotaObservationListQuery(filter)
	rows, err := r.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.GrokQuotaObservation, 0)
	for rows.Next() {
		obs, err := scanGrokQuotaObservation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, obs)
	}
	return out, rows.Err()
}

func buildGrokQuotaObservationListQuery(filter service.GrokQuotaObservationFilter) (string, []any) {
	var conds []string
	var args []any
	add := func(cond string, arg any) {
		args = append(args, arg)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	if filter.AccountID > 0 {
		add("account_id = $%d", filter.AccountID)
	}
	if filter.Model != "" {
		add("model = $%d", filter.Model)
	}
	if filter.Since != nil {
		add("observed_at >= $%d", filter.Since.UTC())
	}
	if filter.Until != nil {
		add("observed_at < $%d", filter.Until.UTC())
	}
	query := "SELECT " + grokQuotaObservationSelectColumns + " FROM grok_quota_observations"
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, filter.Limit)
	query += fmt.Sprintf(" ORDER BY observed_at DESC, id DESC LIMIT $%d", len(args))
	return query, args
}

func scanGrokQuotaObservation(rows *sql.Rows) (service.GrokQuotaObservation, error) {
	var obs service.GrokQuotaObservation
	var reqLimit, reqRemaining, tokLimit, tokRemaining, reqTokens sql.NullInt64
	var headersJSON []byte
	err := rows.Scan(&obs.ID, &obs.AccountID, &obs.Model, &obs.ObservedAt, &obs.StatusCode,
		&reqLimit, &reqRemaining, &tokLimit, &tokRemaining,
		&obs.Plan, &reqTokens, &headersJSON, &obs.Message, &obs.Source)
	if err != nil {
		return obs, err
	}
	obs.RequestsLimit, obs.RequestsRemaining = scannedInt64Ptr(reqLimit), scannedInt64Ptr(reqRemaining)
	obs.TokensLimit, obs.TokensRemaining = scannedInt64Ptr(tokLimit), scannedInt64Ptr(tokRemaining)
	obs.RequestTokens = scannedInt64Ptr(reqTokens)
	obs.Headers = map[string]string{}
	if len(headersJSON) > 0 {
		if err := json.Unmarshal(headersJSON, &obs.Headers); err != nil {
			return obs, fmt.Errorf("decode grok quota observation headers: %w", err)
		}
	}
	return obs, nil
}

func scannedInt64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

// -----------------------------------------------------------------------------
// retention
// -----------------------------------------------------------------------------

// DeleteGrokQuotaObservationsBefore 分批删除 cutoff 之前的行，返回删除总数；ctx 取消时带回已删数量。
func (r *grokQuotaObservationRepository) DeleteGrokQuotaObservationsBefore(ctx context.Context, cutoff time.Time, batchSize int) (int64, error) {
	if batchSize <= 0 {
		return 0, nil
	}
	var total int64
	for i := 0; i < grokQuotaObservationMaxDeleteBatches; i++ {
		res, err := r.sql.ExecContext(ctx, deleteGrokQuotaObservationsBatchSQL, cutoff.UTC(), batchSize)
		if err != nil {
			return total, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += affected
		if affected < int64(batchSize) {
			return total, nil
		}
	}
	return total, nil
}
