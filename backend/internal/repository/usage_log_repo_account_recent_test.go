//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestUsageLogRepositoryGetAccountRecentRequestBreakdown_SummaryAndGroups(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newUsageLogRepositoryWithSQL(nil, db)

	start := time.Date(2026, 9, 7, 9, 45, 0, 0, time.UTC)
	end := time.Date(2026, 9, 7, 10, 0, 0, 0, time.UTC)

	mock.ExpectQuery(`(?s)FROM usage_logs ul\s+LEFT JOIN api_keys k`).
		WithArgs(int64(7), start, end).
		WillReturnRows(sqlmock.NewRows([]string{"api_key_id", "key_name", "requests", "cost"}).
			AddRow(int64(3), "key-a", int64(10), 1.5).
			AddRow(int64(4), "key-b", int64(2), 0.3))

	mock.ExpectQuery(`(?s)COALESCE\(NULLIF\(TRIM\(ul\.requested_model\), ''\), ul\.model\) AS display_model`).
		WithArgs(int64(7), start, end).
		WillReturnRows(sqlmock.NewRows([]string{"display_model", "requests", "cost"}).
			AddRow("gpt-5", int64(12), 1.8))

	mock.ExpectQuery(`(?s)COUNT\(DISTINCT ul\.user_id\) AS distinct_users.*COUNT\(DISTINCT ul\.api_key_id\) AS distinct_api_keys.*cache_creation_tokens`).
		WithArgs(int64(7), start, end).
		WillReturnRows(sqlmock.NewRows([]string{
			"distinct_users",
			"distinct_api_keys",
			"distinct_models",
			"avg_duration_ms",
			"avg_first_token_ms",
			"input_tokens",
			"output_tokens",
			"cache_read_tokens",
			"cache_creation_tokens",
			"total_tokens",
			"total_cost",
			"actual_cost",
		}).AddRow(
			int64(4),
			int64(2),
			int64(1),
			1234.5,
			250.25,
			int64(1000),
			int64(2000),
			int64(300),
			int64(400),
			int64(3700),
			2.4,
			1.8,
		))

	result, err := repo.GetAccountRecentRequestBreakdown(context.Background(), 7, start, end)
	require.NoError(t, err)
	require.Equal(t, int64(12), result.TotalRequests)
	require.Len(t, result.ByAPIKey, 2)
	require.Len(t, result.ByModel, 1)

	require.Equal(t, int64(4), result.Summary.DistinctUsers)
	require.Equal(t, int64(2), result.Summary.DistinctAPIKeys)
	require.Equal(t, int64(1), result.Summary.DistinctModels)
	require.NotNil(t, result.Summary.AvgDurationMs)
	require.InDelta(t, 1234.5, *result.Summary.AvgDurationMs, 1e-9)
	require.NotNil(t, result.Summary.AvgFirstTokenMs)
	require.InDelta(t, 250.25, *result.Summary.AvgFirstTokenMs, 1e-9)
	require.Equal(t, int64(1000), result.Summary.InputTokens)
	require.Equal(t, int64(2000), result.Summary.OutputTokens)
	require.Equal(t, int64(300), result.Summary.CacheReadTokens)
	require.Equal(t, int64(400), result.Summary.CacheCreationTokens)
	require.Equal(t, int64(3700), result.Summary.TotalTokens)
	require.InDelta(t, 2.4, result.Summary.TotalCost, 1e-9)
	require.InDelta(t, 1.8, result.Summary.ActualCost, 1e-9)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUsageLogRepositoryGetAccountRecentRequestBreakdown_EmptyWindowNullAverages(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newUsageLogRepositoryWithSQL(nil, db)

	start := time.Date(2026, 9, 7, 9, 55, 0, 0, time.UTC)
	end := time.Date(2026, 9, 7, 10, 0, 0, 0, time.UTC)

	mock.ExpectQuery(`(?s)FROM usage_logs ul\s+LEFT JOIN api_keys k`).
		WithArgs(int64(7), start, end).
		WillReturnRows(sqlmock.NewRows([]string{"api_key_id", "key_name", "requests", "cost"}))

	mock.ExpectQuery(`(?s)COALESCE\(NULLIF\(TRIM\(ul\.requested_model\), ''\), ul\.model\) AS display_model`).
		WithArgs(int64(7), start, end).
		WillReturnRows(sqlmock.NewRows([]string{"display_model", "requests", "cost"}))

	mock.ExpectQuery(`(?s)COUNT\(DISTINCT ul\.user_id\) AS distinct_users`).
		WithArgs(int64(7), start, end).
		WillReturnRows(sqlmock.NewRows([]string{
			"distinct_users",
			"distinct_api_keys",
			"distinct_models",
			"avg_duration_ms",
			"avg_first_token_ms",
			"input_tokens",
			"output_tokens",
			"cache_read_tokens",
			"cache_creation_tokens",
			"total_tokens",
			"total_cost",
			"actual_cost",
		}).AddRow(
			int64(0),
			int64(0),
			int64(0),
			nil,
			nil,
			int64(0),
			int64(0),
			int64(0),
			int64(0),
			int64(0),
			0.0,
			0.0,
		))

	result, err := repo.GetAccountRecentRequestBreakdown(context.Background(), 7, start, end)
	require.NoError(t, err)
	require.Equal(t, int64(0), result.TotalRequests)
	require.Empty(t, result.ByAPIKey)
	require.Empty(t, result.ByModel)
	require.Nil(t, result.Summary.AvgDurationMs)
	require.Nil(t, result.Summary.AvgFirstTokenMs)
	require.Equal(t, int64(0), result.Summary.TotalTokens)
	require.NoError(t, mock.ExpectationsWereMet())
}
