//go:build unit

package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

var quotaWindowHistoryTestColumns = []string{
	"id", "account_id", "platform", "window_type", "window_start", "window_end",
	"peak_utilization", "last_utilization", "pause_triggered",
	"total_requests", "total_tokens", "input_tokens", "output_tokens",
	"cache_read_tokens", "cache_creation_tokens", "total_cost", "total_user_cost",
	"model_breakdown", "status", "settled_at", "created_at", "updated_at",
}

func TestAccountQuotaWindowHistoryRepo_UpsertObservationUsesToleranceWindow(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newAccountQuotaWindowHistoryRepositoryWithSQL(db)
	winStart := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	winEnd := time.Date(2026, 12, 9, 5, 0, 0, 0, time.UTC)

	mock.ExpectExec(`(?s)WITH nearest AS \(.*window_end BETWEEN \$8::timestamptz AND \$9::timestamptz.*`+
		`touched AS \(\s*UPDATE account_quota_window_history AS h.*WHERE h\.id = nearest\.id AND h\.status = 'active'.*`+
		`INSERT INTO account_quota_window_history.*WHERE NOT EXISTS \(SELECT 1 FROM nearest\).*`+
		`ON CONFLICT \(account_id, window_type, window_end\) DO UPDATE SET.*WHERE account_quota_window_history\.status = 'active'`).
		WithArgs(int64(42), "openai", "5h", winStart, winEnd, 78.5, true,
			winEnd.Add(-service.QuotaWindowAnchorTolerance), winEnd.Add(service.QuotaWindowAnchorTolerance)).
		WillReturnResult(sqlmock.NewResult(1, 1))

	err := repo.UpsertAccountQuotaWindowObservation(context.Background(), service.AccountQuotaWindowObservation{
		AccountID: 42, Platform: " OpenAI ", WindowType: "5H", WindowStart: winStart, WindowEnd: winEnd,
		Utilization: 78.5, PauseTriggered: true,
	})
	require.NoError(t, err)

	require.NoError(t, repo.UpsertAccountQuotaWindowObservation(context.Background(), service.AccountQuotaWindowObservation{AccountID: 0, WindowEnd: winEnd}))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAccountQuotaWindowHistoryRepo_UpdateSnapshotPassesSettleFlag(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newAccountQuotaWindowHistoryRepositoryWithSQL(db)
	breakdown := []service.AccountQuotaWindowModelBreakdown{{
		Model: "gpt-5", UpstreamModel: "gpt-5-codex", Requests: 10, TotalTokens: 15000,
		InputTokens: 10000, OutputTokens: 3000, CacheReadTokens: 1500, CacheCreationTokens: 500, Cost: 1.25, UserCost: 1.5,
	}}
	expectedJSON, err := json.Marshal(breakdown)
	require.NoError(t, err)
	totals := service.AccountQuotaWindowUsageTotals{
		TotalRequests: 10, TotalTokens: 15000, InputTokens: 10000, OutputTokens: 3000,
		CacheReadTokens: 1500, CacheCreationTokens: 500, TotalCost: 1.25, TotalUserCost: 1.5,
	}
	pattern := `(?s)UPDATE account_quota_window_history\s+SET total_requests = \$1.*model_breakdown = \$9::jsonb.*` +
		`status = CASE WHEN \$10::boolean THEN 'settled' ELSE status END.*` +
		`settled_at = CASE WHEN \$10::boolean THEN COALESCE\(settled_at, NOW\(\)\) ELSE settled_at END.*` +
		`WHERE id = \$11 AND status = 'active'`

	for _, settle := range []bool{false, true} {
		mock.ExpectExec(pattern).
			WithArgs(int64(10), int64(15000), int64(10000), int64(3000), int64(1500), int64(500), 1.25, 1.5, string(expectedJSON), settle, int64(99)).
			WillReturnResult(sqlmock.NewResult(0, 1))
		err = repo.UpdateAccountQuotaWindowSnapshot(context.Background(), service.AccountQuotaWindowSnapshotUpdate{
			ID: 99, Totals: totals, ModelBreakdown: breakdown, Settle: settle,
		})
		require.NoError(t, err)
	}

	mock.ExpectExec(pattern).
		WithArgs(int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), 0.0, 0.0, "[]", true, int64(100)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.UpdateAccountQuotaWindowSnapshot(context.Background(), service.AccountQuotaWindowSnapshotUpdate{ID: 100, Settle: true}))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAccountQuotaWindowHistoryRepo_ListDueAndByAccount(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newAccountQuotaWindowHistoryRepositoryWithSQL(db)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	winStart := now.Add(-5 * time.Hour)
	settledAt := now.Add(3 * time.Minute)
	breakdownJSON := `[{"model":"claude-sonnet-4-6","requests":5,"total_tokens":5000,"input_tokens":3000,"output_tokens":2000,"cache_read_tokens":0,"cache_creation_tokens":0,"cost":0.5,"user_cost":0.6}]`

	cursorEnd := now.Add(-time.Hour)
	mock.ExpectQuery(`(?s)FROM account_quota_window_history\s+WHERE status = 'active' AND window_end <= \$1::timestamptz\s+AND \(window_end, id\) > \(\$2::timestamptz, \$3::bigint\)\s+ORDER BY window_end ASC, id ASC\s+LIMIT \$4`).
		WithArgs(now, cursorEnd, int64(5), 100).
		WillReturnRows(sqlmock.NewRows(quotaWindowHistoryTestColumns).AddRow(
			int64(6), int64(7), "anthropic", "5h", winStart, now,
			82.0, 80.0, false, int64(5), int64(5000), int64(3000), int64(2000), int64(0), int64(0),
			0.5, 0.6, []byte(breakdownJSON), "active", nil, winStart, now,
		))
	activeRows, err := repo.ListDueQuotaWindowHistory(context.Background(), now, service.QuotaWindowCursor{WindowEnd: cursorEnd, ID: 5}, 100)
	require.NoError(t, err)
	require.Len(t, activeRows, 1)
	require.Equal(t, int64(6), activeRows[0].ID)
	require.Equal(t, int64(5000), activeRows[0].TotalTokens)
	require.Nil(t, activeRows[0].SettledAt)
	require.Equal(t, "claude-sonnet-4-6", activeRows[0].ModelBreakdown[0].Model)

	mock.ExpectQuery(`(?s)WHERE account_id = \$1 AND \(\$2::text = '' OR window_type = \$2::text\)\s+ORDER BY window_end DESC, id DESC\s+LIMIT \$3`).
		WithArgs(int64(7), "5h", 30).
		WillReturnRows(sqlmock.NewRows(quotaWindowHistoryTestColumns).AddRow(
			int64(2), int64(7), "anthropic", "5h", winStart, now,
			95.0, 95.0, true, int64(5), int64(5000), int64(3000), int64(2000), int64(0), int64(0),
			0.5, 0.6, []byte("null"), "settled", settledAt, winStart, settledAt,
		))
	historyRows, err := repo.ListAccountQuotaWindowHistory(context.Background(), 7, " 5H ", 30)
	require.NoError(t, err)
	require.Len(t, historyRows, 1)
	require.Equal(t, "settled", historyRows[0].Status)
	require.NotNil(t, historyRows[0].SettledAt)
	require.True(t, historyRows[0].PauseTriggered)
	require.NotNil(t, historyRows[0].ModelBreakdown)
	require.Empty(t, historyRows[0].ModelBreakdown)

	empty, err := repo.ListAccountQuotaWindowHistory(context.Background(), 0, "", 30)
	require.NoError(t, err)
	require.Empty(t, empty)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAccountQuotaWindowHistoryRepo_GetAccountWindowModelBreakdown(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newAccountQuotaWindowHistoryRepositoryWithSQL(db)
	start := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 9, 5, 0, 0, 0, time.UTC)

	mock.ExpectQuery(`(?s)COALESCE\(NULLIF\(TRIM\(requested_model\), ''\), model\) AS model.*FROM usage_logs\s+`+
		`WHERE account_id = \$1 AND created_at >= \$2 AND created_at < \$3\s+GROUP BY 1, 2\s+ORDER BY total_tokens DESC, requests DESC, model ASC`).
		WithArgs(int64(11), start, end).
		WillReturnRows(sqlmock.NewRows([]string{
			"model", "upstream_model", "requests", "total_tokens", "input_tokens",
			"output_tokens", "cache_read_tokens", "cache_creation_tokens", "cost", "user_cost",
		}).
			AddRow("gpt-5", "gpt-5-codex", int64(20), int64(50000), int64(30000), int64(10000), int64(8000), int64(2000), 2.5, 3.0).
			AddRow("gpt-5-mini", "", int64(10), int64(10000), int64(7000), int64(3000), int64(0), int64(0), 0.2, 0.25))

	items, err := repo.GetAccountWindowModelBreakdown(context.Background(), 11, start, end)
	require.NoError(t, err)
	require.Len(t, items, 2)
	require.Equal(t, "gpt-5-codex", items[0].UpstreamModel)
	require.Equal(t, int64(50000), items[0].TotalTokens)
	require.InDelta(t, 3.0, items[0].UserCost, 1e-9)

	none, err := repo.GetAccountWindowModelBreakdown(context.Background(), 11, end, start)
	require.NoError(t, err)
	require.Empty(t, none)
	require.NoError(t, mock.ExpectationsWereMet())
}
