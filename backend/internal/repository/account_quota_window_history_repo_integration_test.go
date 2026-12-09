//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// 真实 PostgreSQL 上验证：容忍度内的锚点抖动归并为同一期、封存后不可改写、游标分页。
func TestAccountQuotaWindowHistoryRepo_UpsertSettleAndListOnPostgres(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	repo := newAccountQuotaWindowHistoryRepositoryWithSQL(tx)
	const accountID = int64(987654321)
	end := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	obs := service.AccountQuotaWindowObservation{
		AccountID: accountID, Platform: "openai", WindowType: service.QuotaWindowType5h,
		WindowStart: end.Add(-5 * time.Hour), WindowEnd: end, Utilization: 40,
	}

	require.NoError(t, repo.UpsertAccountQuotaWindowObservation(ctx, obs))
	drifted := obs
	drifted.WindowEnd = end.Add(2 * time.Second)
	drifted.WindowStart = drifted.WindowEnd.Add(-5 * time.Hour)
	drifted.Utilization = 70
	drifted.PauseTriggered = true
	require.NoError(t, repo.UpsertAccountQuotaWindowObservation(ctx, drifted))
	lower := obs
	lower.Utilization = 55
	require.NoError(t, repo.UpsertAccountQuotaWindowObservation(ctx, lower))

	rows, err := repo.ListAccountQuotaWindowHistory(ctx, accountID, "", 10)
	require.NoError(t, err)
	require.Len(t, rows, 1, "drifted anchors must collapse into one window")
	row := rows[0]
	require.True(t, row.WindowEnd.Equal(end))
	require.InDelta(t, 70, row.PeakUtilization, 1e-9)
	require.InDelta(t, 55, row.LastUtilization, 1e-9)
	require.True(t, row.PauseTriggered)
	require.Equal(t, service.QuotaWindowStatusActive, row.Status)

	nextWindow := obs
	nextWindow.WindowEnd = end.Add(5 * time.Hour)
	nextWindow.WindowStart = end
	require.NoError(t, repo.UpsertAccountQuotaWindowObservation(ctx, nextWindow))

	update := service.AccountQuotaWindowSnapshotUpdate{
		ID:     row.ID,
		Totals: service.AccountQuotaWindowUsageTotals{TotalRequests: 3, TotalTokens: 300, TotalCost: 0.3},
		ModelBreakdown: []service.AccountQuotaWindowModelBreakdown{
			{Model: "gpt-5", Requests: 3, TotalTokens: 300, Cost: 0.3},
		},
		Settle: true,
	}
	require.NoError(t, repo.UpdateAccountQuotaWindowSnapshot(ctx, update))
	update.Totals.TotalRequests = 999
	require.NoError(t, repo.UpdateAccountQuotaWindowSnapshot(ctx, update), "settled rows are silently immutable")
	late := obs
	late.Utilization = 99
	require.NoError(t, repo.UpsertAccountQuotaWindowObservation(ctx, late))

	rows, err = repo.ListAccountQuotaWindowHistory(ctx, accountID, service.QuotaWindowType5h, 10)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.True(t, rows[0].WindowEnd.Equal(nextWindow.WindowEnd))
	settled := rows[1]
	require.Equal(t, service.QuotaWindowStatusSettled, settled.Status)
	require.NotNil(t, settled.SettledAt)
	require.Equal(t, int64(3), settled.TotalRequests)
	require.InDelta(t, 70, settled.PeakUtilization, 1e-9)
	require.Len(t, settled.ModelBreakdown, 1)

	due, err := repo.ListDueQuotaWindowHistory(ctx, nextWindow.WindowEnd, service.QuotaWindowCursor{}, 1000)
	require.NoError(t, err)
	require.Contains(t, quotaWindowRecordIDs(due), rows[0].ID)
	require.NotContains(t, quotaWindowRecordIDs(due), settled.ID, "settled rows are never rescanned")
	notYetDue, err := repo.ListDueQuotaWindowHistory(ctx, nextWindow.WindowEnd.Add(-time.Second), service.QuotaWindowCursor{}, 1000)
	require.NoError(t, err)
	require.NotContains(t, quotaWindowRecordIDs(notYetDue), rows[0].ID, "windows before their end are skipped")
	afterCursor, err := repo.ListDueQuotaWindowHistory(ctx, nextWindow.WindowEnd, service.QuotaWindowCursor{WindowEnd: rows[0].WindowEnd, ID: rows[0].ID}, 1000)
	require.NoError(t, err)
	require.NotContains(t, quotaWindowRecordIDs(afterCursor), rows[0].ID)

	breakdown, err := repo.GetAccountWindowModelBreakdown(ctx, accountID, obs.WindowStart, end)
	require.NoError(t, err)
	require.Empty(t, breakdown)
}

func quotaWindowRecordIDs(rows []service.AccountQuotaWindowHistoryRecord) []int64 {
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}
