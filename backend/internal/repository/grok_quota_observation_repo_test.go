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

var grokQuotaObservationTestColumns = []string{
	"id", "account_id", "model", "observed_at", "status_code",
	"requests_limit", "requests_remaining", "tokens_limit", "tokens_remaining",
	"plan", "request_id", "headers", "message", "source",
}

func grokRepoTestInt64Ptr(v int64) *int64 { return &v }

func TestGrokQuotaObservationRepo_InsertBatchesMultiRowValues(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newGrokQuotaObservationRepositoryWithSQL(db)
	at := time.Date(2026, 12, 10, 8, 0, 0, 0, time.FixedZone("CST", 8*3600))
	rows := []service.GrokQuotaObservation{
		{
			AccountID: 1, Model: "grok-4.7", ObservedAt: at, StatusCode: 200,
			RequestsLimit: grokRepoTestInt64Ptr(8300), RequestsRemaining: grokRepoTestInt64Ptr(0),
			Plan: "supergrok_heavy", RequestID: "client:req-1", Headers: map[string]string{"retry-after": "5"}, Source: "response",
		},
		{AccountID: 2, ObservedAt: at, StatusCode: 502, Message: "bad gateway", Source: "error"},
	}

	mock.ExpectExec(`(?s)INSERT INTO grok_quota_observations \(account_id, model, observed_at, status_code,.*plan, request_id, headers, message, source\) VALUES `+
		`\(\$1, \$2, .*\$11::jsonb, \$12, \$13\), \(\$14, .*\$24::jsonb, \$25, \$26\)$`).
		WithArgs(
			int64(1), "grok-4.7", at.UTC(), 200, int64(8300), int64(0), nil, nil, "supergrok_heavy", "client:req-1", `{"retry-after":"5"}`, nil, "response",
			int64(2), "", at.UTC(), 502, nil, nil, nil, nil, nil, nil, `{}`, "bad gateway", "error",
		).
		WillReturnResult(sqlmock.NewResult(0, 2))

	require.NoError(t, repo.InsertGrokQuotaObservations(context.Background(), rows))
	require.NoError(t, repo.InsertGrokQuotaObservations(context.Background(), nil), "empty batch is a no-op")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGrokQuotaObservationRepo_ListBuildsOnlyPresentConditions(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newGrokQuotaObservationRepositoryWithSQL(db)
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)

	mock.ExpectQuery(`(?s)SELECT id, account_id, .*FROM grok_quota_observations `+
		`WHERE account_id = \$1 AND model = \$2 AND observed_at >= \$3 ORDER BY observed_at DESC, id DESC LIMIT \$4$`).
		WithArgs(int64(5), "grok-4.7", since, 500).
		WillReturnRows(sqlmock.NewRows(grokQuotaObservationTestColumns).
			AddRow(int64(9), int64(5), "grok-4.7", at, 429, int64(8300), int64(0), nil, nil, "", "local:req-9", []byte(`{"retry-after":"30"}`), "slow down", "error"))

	got, err := repo.ListGrokQuotaObservations(context.Background(), service.GrokQuotaObservationFilter{
		AccountID: 5, Model: "grok-4.7", Since: &since, Limit: 500,
	})
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, int64(9), got[0].ID)
	require.Equal(t, int64(0), *got[0].RequestsRemaining)
	require.Nil(t, got[0].TokensLimit)
	require.Equal(t, "30", got[0].Headers["retry-after"])
	require.Equal(t, "slow down", got[0].Message)
	require.Equal(t, "local:req-9", got[0].RequestID)

	mock.ExpectQuery(`(?s)FROM grok_quota_observations ORDER BY observed_at DESC, id DESC LIMIT \$1$`).
		WithArgs(10).
		WillReturnRows(sqlmock.NewRows(grokQuotaObservationTestColumns))
	got, err = repo.ListGrokQuotaObservations(context.Background(), service.GrokQuotaObservationFilter{Limit: 10})
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Empty(t, got)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGrokQuotaObservationRepo_DeleteLoopsUntilShortBatch(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newGrokQuotaObservationRepositoryWithSQL(db)
	cutoff := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	pattern := `(?s)DELETE FROM grok_quota_observations\s+WHERE id IN \(\s*SELECT id FROM grok_quota_observations\s+WHERE observed_at < \$1\s+ORDER BY observed_at\s+LIMIT \$2`

	mock.ExpectExec(pattern).WithArgs(cutoff, 2).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(pattern).WithArgs(cutoff, 2).WillReturnResult(sqlmock.NewResult(0, 1))

	deleted, err := repo.DeleteGrokQuotaObservationsBefore(context.Background(), cutoff, 2)
	require.NoError(t, err)
	require.Equal(t, int64(3), deleted)
	require.NoError(t, mock.ExpectationsWereMet())
}
