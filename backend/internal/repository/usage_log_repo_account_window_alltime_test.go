//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestUsageLogRepository_GetAccountWindowStatsByRanges_MultiWindowAndEmpty(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newUsageLogRepositoryWithSQL(nil, db)

	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	q0Start := now.Add(-5 * time.Hour)
	q1Start := now.Add(-7 * 24 * time.Hour)
	q2Start := now.Add(-24 * time.Hour)

	queries := []usagestats.AccountWindowRangeQuery{
		{AccountID: 101, StartTime: q0Start, EndTime: now},
		{AccountID: 101, StartTime: q1Start, EndTime: now},
		{AccountID: 202, StartTime: q2Start, EndTime: now},
	}

	mock.ExpectQuery(`(?s)WITH req AS.*FROM UNNEST\(\$1::bigint\[\], \$2::bigint\[\], \$3::text\[\], \$4::text\[\]\).*LEFT JOIN usage_logs ul`).
		WithArgs(
			pq.Array([]int64{0, 1, 2}),
			pq.Array([]int64{101, 101, 202}),
			pq.Array([]string{
				q0Start.UTC().Format(time.RFC3339Nano),
				q1Start.UTC().Format(time.RFC3339Nano),
				q2Start.UTC().Format(time.RFC3339Nano),
			}),
			pq.Array([]string{
				now.UTC().Format(time.RFC3339Nano),
				now.UTC().Format(time.RFC3339Nano),
				now.UTC().Format(time.RFC3339Nano),
			}),
		).
		WillReturnRows(sqlmock.NewRows([]string{
			"req_idx",
			"requests",
			"tokens",
			"input_tokens",
			"output_tokens",
			"cache_read_tokens",
			"cache_creation_tokens",
			"cost",
			"standard_cost",
			"user_cost",
		}).
			AddRow(int64(0), int64(15), int64(15000), int64(8000), int64(4000), int64(2000), int64(1000), 1.25, 1.0, 1.5).
			AddRow(int64(1), int64(120), int64(120000), int64(60000), int64(30000), int64(20000), int64(10000), 12.5, 10.0, 15.0))

	results, err := repo.GetAccountWindowStatsByRanges(context.Background(), queries)
	require.NoError(t, err)
	require.Len(t, results, 3)

	require.Equal(t, int64(15), results[0].Requests)
	require.Equal(t, int64(15000), results[0].Tokens)
	require.Equal(t, int64(8000), results[0].InputTokens)
	require.Equal(t, int64(4000), results[0].OutputTokens)
	require.Equal(t, int64(2000), results[0].CacheReadTokens)
	require.Equal(t, int64(1000), results[0].CacheCreationTokens)
	require.InDelta(t, 1.25, results[0].Cost, 1e-9)
	require.InDelta(t, 1.0, results[0].StandardCost, 1e-9)
	require.InDelta(t, 1.5, results[0].UserCost, 1e-9)

	require.Equal(t, int64(120), results[1].Requests)
	require.Equal(t, int64(120000), results[1].Tokens)
	require.InDelta(t, 12.5, results[1].Cost, 1e-9)

	// Index 2 was not returned by DB rows -> safely defaulted to zero-value AccountStats.
	require.NotNil(t, results[2])
	require.Equal(t, int64(0), results[2].Requests)
	require.Equal(t, int64(0), results[2].Tokens)
	require.InDelta(t, 0.0, results[2].Cost, 1e-9)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUsageLogRepository_GetAccountWindowStatsByRanges_EmptyInput(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newUsageLogRepositoryWithSQL(nil, db)

	results, err := repo.GetAccountWindowStatsByRanges(context.Background(), nil)
	require.NoError(t, err)
	require.Empty(t, results)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUsageLogRepository_GetAccountAllTimeStats_WithData(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newUsageLogRepositoryWithSQL(nil, db)

	firstUsed := time.Date(2026, 1, 15, 8, 30, 0, 0, time.UTC)
	lastUsed := time.Date(2026, 9, 10, 11, 45, 0, 0, time.UTC)

	mock.ExpectQuery(`(?s)SELECT.*COUNT\(\*\) AS total_requests.*COALESCE\(SUM\(input_tokens::bigint\), 0\)::bigint AS input_tokens.*COUNT\(DISTINCT DATE\(created_at AT TIME ZONE \$2\)\) AS actual_days_used.*MIN\(created_at\) AS first_used_at.*MAX\(created_at\) AS last_used_at.*FROM usage_logs.*WHERE account_id = \$1`).
		WithArgs(int64(42), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{
			"total_requests",
			"input_tokens",
			"output_tokens",
			"cache_read_tokens",
			"cache_creation_tokens",
			"total_cost",
			"total_user_cost",
			"total_standard_cost",
			"actual_days_used",
			"first_used_at",
			"last_used_at",
		}).AddRow(
			int64(5000),
			int64(3000000000),
			int64(1500000000),
			int64(400000000),
			int64(100000000),
			245.5,
			300.75,
			200.25,
			47,
			firstUsed,
			lastUsed,
		))

	stats, err := repo.GetAccountAllTimeStats(context.Background(), 42)
	require.NoError(t, err)
	require.NotNil(t, stats)
	require.Equal(t, int64(5000), stats.TotalRequests)
	require.Equal(t, int64(3000000000), stats.InputTokens)
	require.Equal(t, int64(1500000000), stats.OutputTokens)
	require.Equal(t, int64(400000000), stats.CacheReadTokens)
	require.Equal(t, int64(100000000), stats.CacheCreationTokens)
	require.Equal(t, int64(5000000000), stats.TotalTokens)
	require.InDelta(t, 245.5, stats.TotalCost, 1e-9)
	require.InDelta(t, 300.75, stats.TotalUserCost, 1e-9)
	require.InDelta(t, 200.25, stats.TotalStandardCost, 1e-9)
	require.Equal(t, 47, stats.ActualDaysUsed)
	require.NotNil(t, stats.FirstUsedAt)
	require.True(t, stats.FirstUsedAt.Equal(firstUsed))
	require.NotNil(t, stats.LastUsedAt)
	require.True(t, stats.LastUsedAt.Equal(lastUsed))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUsageLogRepository_GetAccountAllTimeStats_EmptyAccount(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newUsageLogRepositoryWithSQL(nil, db)

	mock.ExpectQuery(`(?s)SELECT.*COUNT\(\*\) AS total_requests.*FROM usage_logs.*WHERE account_id = \$1`).
		WithArgs(int64(99), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{
			"total_requests",
			"input_tokens",
			"output_tokens",
			"cache_read_tokens",
			"cache_creation_tokens",
			"total_cost",
			"total_user_cost",
			"total_standard_cost",
			"actual_days_used",
			"first_used_at",
			"last_used_at",
		}).AddRow(
			int64(0),
			int64(0),
			int64(0),
			int64(0),
			int64(0),
			0.0,
			0.0,
			0.0,
			0,
			nil,
			nil,
		))

	stats, err := repo.GetAccountAllTimeStats(context.Background(), 99)
	require.NoError(t, err)
	require.NotNil(t, stats)
	require.Equal(t, int64(0), stats.TotalRequests)
	require.Equal(t, int64(0), stats.TotalTokens)
	require.Equal(t, 0, stats.ActualDaysUsed)
	require.Nil(t, stats.FirstUsedAt)
	require.Nil(t, stats.LastUsedAt)
	require.NoError(t, mock.ExpectationsWereMet())
}
