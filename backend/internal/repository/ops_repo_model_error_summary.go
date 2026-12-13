package repository

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

var _ service.OpsModelErrorSummaryReader = (*opsRepository)(nil)

// ============================================================================
// 按模型汇总的上游错误：三条只读聚合（口径见 service/ops_model_error_summary.go）
// ----------------------------------------------------------------------------
// 索引：WHERE 以 created_at 区间开头，无筛选时走 idx_ops_error_logs_created_at，
// 带平台走 idx_ops_error_logs_platform_time，带分组走 idx_ops_error_logs_group_time。
// 时间窗最长 7d，无需新增 (model, ...) 索引：模型是聚合键而不是筛选条件。
//
// LIMIT 防护：每条查询多取 1 行用来判定是否被截断，截断时 Truncated=true。
// 计数查询按 COUNT 倒序，被截掉的永远是最零碎的组合。
// ============================================================================

const opsModelErrorRowLimit = 5000

// opsModelErrorModelExpr：客户端请求模型优先，旧行退回 model 列。
const opsModelErrorModelExpr = `COALESCE(NULLIF(requested_model, ''), model, '')`

// opsModelErrorStatusExpr：上游给了 >=400 的码就用上游码，否则用客户端码。
// 由于 WHERE 已保证两者至少有一个 >=400，分档结果恒 >=400。
const opsModelErrorStatusExpr = `CASE WHEN COALESCE(upstream_status_code, 0) >= 400 THEN upstream_status_code ELSE COALESCE(status_code, 0) END`

const opsModelErrorBaseWhere = `
WHERE created_at >= $1
  AND created_at < $2
  AND NOT COALESCE(is_count_tokens, false)
  AND (COALESCE(status_code, 0) >= 400 OR COALESCE(upstream_status_code, 0) >= 400)
  AND ` + opsModelErrorModelExpr + ` <> ''`

// 账号明细：带 account_id，且不是本地请求校验 / 本地鉴权 / 调度失败。
const opsModelErrorAccountPredicate = `
  AND account_id IS NOT NULL
  AND COALESCE(error_phase, '') NOT IN ('request', 'auth', 'routing')`

// 无可用账号：调度阶段失败、没有落到任何账号。
const opsModelErrorNoAccountPredicate = `
  AND account_id IS NULL
  AND error_phase = 'routing'`

var opsModelErrorLimitClause = "\nLIMIT " + strconv.Itoa(opsModelErrorRowLimit+1)

func opsModelErrorStatusSQL(where string) string {
	return `
SELECT
  ` + opsModelErrorModelExpr + ` AS model,
  account_id,
  ` + opsModelErrorStatusExpr + ` AS status_code,
  COUNT(*) AS cnt,
  MAX(created_at) AS last_at
FROM ops_error_logs` + where + opsModelErrorAccountPredicate + `
GROUP BY 1, 2, 3
ORDER BY 4 DESC, 1, 2, 3` + opsModelErrorLimitClause
}

func opsModelErrorLastSQL(where string) string {
	return `
SELECT DISTINCT ON (` + opsModelErrorModelExpr + `, account_id)
  ` + opsModelErrorModelExpr + ` AS model,
  account_id,
  created_at,
  LEFT(COALESCE(NULLIF(upstream_error_message, ''), error_message, ''), 1000) AS message
FROM ops_error_logs` + where + opsModelErrorAccountPredicate + `
ORDER BY ` + opsModelErrorModelExpr + `, account_id, created_at DESC, id DESC` + opsModelErrorLimitClause
}

func opsModelErrorNoAccountSQL(where string) string {
	return `
SELECT
  ` + opsModelErrorModelExpr + ` AS model,
  COUNT(*) AS cnt,
  MAX(created_at) AS last_at
FROM ops_error_logs` + where + opsModelErrorNoAccountPredicate + `
GROUP BY 1
ORDER BY 2 DESC, 1` + opsModelErrorLimitClause
}

// buildOpsModelErrorWhere 拼时间窗 + 可选的平台 / 分组筛选，占位符按出现顺序编号。
func buildOpsModelErrorWhere(f *service.OpsModelErrorSummaryFilter) (string, []any) {
	where := opsModelErrorBaseWhere
	args := []any{f.Since.UTC(), f.Until.UTC()}
	if platform := strings.TrimSpace(f.Platform); platform != "" {
		args = append(args, platform)
		where += "\n  AND platform = $" + strconv.Itoa(len(args))
	}
	if f.GroupID != nil {
		args = append(args, *f.GroupID)
		where += "\n  AND group_id = $" + strconv.Itoa(len(args))
	}
	return where, args
}

// GetModelErrorRows implements service.OpsModelErrorSummaryReader.
func (r *opsRepository) GetModelErrorRows(ctx context.Context, f *service.OpsModelErrorSummaryFilter) (*service.OpsModelErrorRows, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("nil ops repository")
	}
	where, args := buildOpsModelErrorWhere(f)
	statuses, err := r.queryOpsModelErrorStatuses(ctx, where, args)
	if err != nil {
		return nil, err
	}
	var lasts []service.OpsModelErrorLastRow
	if len(statuses) > 0 {
		if lasts, err = r.queryOpsModelErrorLasts(ctx, where, args); err != nil {
			return nil, err
		}
	}
	noAccount, err := r.queryOpsModelNoAccount(ctx, where, args)
	if err != nil {
		return nil, err
	}
	out := &service.OpsModelErrorRows{}
	var cutStatus, cutLast, cutNoAccount bool
	out.Statuses, cutStatus = trimOpsModelErrorRows(statuses)
	out.Lasts, cutLast = trimOpsModelErrorRows(lasts)
	out.NoAccount, cutNoAccount = trimOpsModelErrorRows(noAccount)
	out.Truncated = cutStatus || cutLast || cutNoAccount
	return out, nil
}

func trimOpsModelErrorRows[T any](rows []T) ([]T, bool) {
	if len(rows) > opsModelErrorRowLimit {
		return rows[:opsModelErrorRowLimit], true
	}
	return rows, false
}

func (r *opsRepository) queryOpsModelErrorStatuses(ctx context.Context, where string, args []any) ([]service.OpsModelErrorStatusRow, error) {
	rows, err := r.db.QueryContext(ctx, opsModelErrorStatusSQL(where), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.OpsModelErrorStatusRow, 0)
	for rows.Next() {
		var row service.OpsModelErrorStatusRow
		if err := rows.Scan(&row.Model, &row.AccountID, &row.StatusCode, &row.Count, &row.LastAt); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *opsRepository) queryOpsModelErrorLasts(ctx context.Context, where string, args []any) ([]service.OpsModelErrorLastRow, error) {
	rows, err := r.db.QueryContext(ctx, opsModelErrorLastSQL(where), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.OpsModelErrorLastRow, 0)
	for rows.Next() {
		var row service.OpsModelErrorLastRow
		if err := rows.Scan(&row.Model, &row.AccountID, &row.At, &row.Message); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *opsRepository) queryOpsModelNoAccount(ctx context.Context, where string, args []any) ([]service.OpsModelNoAccountRow, error) {
	rows, err := r.db.QueryContext(ctx, opsModelErrorNoAccountSQL(where), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.OpsModelNoAccountRow, 0)
	for rows.Next() {
		var row service.OpsModelNoAccountRow
		if err := rows.Scan(&row.Model, &row.Count, &row.LastAt); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
