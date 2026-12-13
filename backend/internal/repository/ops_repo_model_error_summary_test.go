//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

var (
	modelErrorSince = time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	modelErrorUntil = time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
)

// 三条语句共享的 WHERE 片段：时间窗走 created_at 索引，模型 / 状态码口径固定。
var modelErrorWhereFragments = []string{
	"FROM ops_error_logs",
	"WHERE created_at >= $1",
	"AND created_at < $2",
	"AND NOT COALESCE(is_count_tokens, false)",
	"AND (COALESCE(status_code, 0) >= 400 OR COALESCE(upstream_status_code, 0) >= 400)",
	"AND COALESCE(NULLIF(requested_model, ''), model, '') <> ''",
}

func modelErrorShape(head []string, tail ...string) string {
	parts := append(append([]string{}, head...), modelErrorWhereFragments...)
	return opsSQLShape(append(parts, tail...)...)
}

func modelErrorStatusColumns() []string {
	return []string{"model", "account_id", "status_code", "cnt", "last_at"}
}

func TestOpsRepositoryGetModelErrorRows_QueryShapeFiltersAndMapping(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := &opsRepository{db: db}
	groupID := int64(3)
	at := modelErrorUntil.Add(-time.Minute)

	statusShape := modelErrorShape(
		[]string{"SELECT", "AS model,", "account_id,", "CASE WHEN COALESCE(upstream_status_code, 0) >= 400 THEN upstream_status_code ELSE COALESCE(status_code, 0) END AS status_code,", "COUNT(*) AS cnt,", "MAX(created_at) AS last_at"},
		"AND platform = $3", "AND group_id = $4",
		"AND account_id IS NOT NULL", "AND COALESCE(error_phase, '') NOT IN ('request', 'auth', 'routing')",
		"GROUP BY 1, 2, 3", "ORDER BY 4 DESC, 1, 2, 3", "LIMIT 5001",
	)
	mock.ExpectQuery(statusShape).
		WithArgs(modelErrorSince, modelErrorUntil, "openai", groupID).
		WillReturnRows(sqlmock.NewRows(modelErrorStatusColumns()).
			AddRow("gpt-5", int64(7), int64(429), int64(9), at).
			AddRow("gpt-5", int64(8), int64(502), int64(2), at))

	lastShape := modelErrorShape(
		[]string{"SELECT DISTINCT ON (COALESCE(NULLIF(requested_model, ''), model, ''), account_id)", "LEFT(COALESCE(NULLIF(upstream_error_message, ''), error_message, ''), 1000) AS message"},
		"AND platform = $3", "AND group_id = $4", "AND account_id IS NOT NULL",
		"ORDER BY COALESCE(NULLIF(requested_model, ''), model, ''), account_id, created_at DESC, id DESC", "LIMIT 5001",
	)
	mock.ExpectQuery(lastShape).
		WithArgs(modelErrorSince, modelErrorUntil, "openai", groupID).
		WillReturnRows(sqlmock.NewRows([]string{"model", "account_id", "created_at", "message"}).
			AddRow("gpt-5", int64(7), at, "rate limited"))

	noAccountShape := modelErrorShape(
		[]string{"SELECT", "COUNT(*) AS cnt,"},
		"AND platform = $3", "AND group_id = $4",
		"AND account_id IS NULL", "AND error_phase = 'routing'",
		"GROUP BY 1", "ORDER BY 2 DESC, 1", "LIMIT 5001",
	)
	mock.ExpectQuery(noAccountShape).
		WithArgs(modelErrorSince, modelErrorUntil, "openai", groupID).
		WillReturnRows(sqlmock.NewRows([]string{"model", "cnt", "last_at"}).AddRow("gpt-5", int64(4), at))

	got, err := repo.GetModelErrorRows(context.Background(), &service.OpsModelErrorSummaryFilter{
		Since: modelErrorSince, Until: modelErrorUntil, Platform: " openai ", GroupID: &groupID,
	})
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
	require.False(t, got.Truncated)
	require.Equal(t, []service.OpsModelErrorStatusRow{
		{Model: "gpt-5", AccountID: 7, StatusCode: 429, Count: 9, LastAt: at},
		{Model: "gpt-5", AccountID: 8, StatusCode: 502, Count: 2, LastAt: at},
	}, got.Statuses)
	require.Equal(t, []service.OpsModelErrorLastRow{{Model: "gpt-5", AccountID: 7, At: at, Message: "rate limited"}}, got.Lasts)
	require.Equal(t, []service.OpsModelNoAccountRow{{Model: "gpt-5", Count: 4, LastAt: at}}, got.NoAccount)
}

// 没有账号级错误时不打第二条 DISTINCT ON；无筛选时只有两个占位符。
func TestOpsRepositoryGetModelErrorRows_NoAccountErrorsSkipsLastQuery(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := &opsRepository{db: db}

	mock.ExpectQuery(opsSQLShape("COUNT(*) AS cnt,", "AND account_id IS NOT NULL")).
		WithArgs(modelErrorSince, modelErrorUntil).
		WillReturnRows(sqlmock.NewRows(modelErrorStatusColumns()))
	mock.ExpectQuery(opsSQLShape("COUNT(*) AS cnt,", "AND account_id IS NULL")).
		WithArgs(modelErrorSince, modelErrorUntil).
		WillReturnRows(sqlmock.NewRows([]string{"model", "cnt", "last_at"}))

	got, err := repo.GetModelErrorRows(context.Background(), &service.OpsModelErrorSummaryFilter{Since: modelErrorSince, Until: modelErrorUntil})
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
	require.Empty(t, got.Statuses)
	require.Empty(t, got.Lasts)
	require.Empty(t, got.NoAccount)
	require.False(t, got.Truncated)
}

// 多取的第 5001 行只用来判定截断，不会出现在结果里。
func TestOpsRepositoryGetModelErrorRows_TruncatesAtLimit(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := &opsRepository{db: db}

	rows := sqlmock.NewRows(modelErrorStatusColumns())
	for i := 0; i <= opsModelErrorRowLimit; i++ {
		rows.AddRow("gpt-5", int64(i+1), int64(500), int64(1), modelErrorUntil)
	}
	mock.ExpectQuery(opsSQLShape("COUNT(*) AS cnt,", "AND account_id IS NOT NULL")).WillReturnRows(rows)
	mock.ExpectQuery(opsSQLShape("SELECT DISTINCT ON")).
		WillReturnRows(sqlmock.NewRows([]string{"model", "account_id", "created_at", "message"}))
	mock.ExpectQuery(opsSQLShape("AND account_id IS NULL")).
		WillReturnRows(sqlmock.NewRows([]string{"model", "cnt", "last_at"}))

	got, err := repo.GetModelErrorRows(context.Background(), &service.OpsModelErrorSummaryFilter{Since: modelErrorSince, Until: modelErrorUntil})
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
	require.True(t, got.Truncated)
	require.Len(t, got.Statuses, opsModelErrorRowLimit)
}
