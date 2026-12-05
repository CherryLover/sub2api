package repository

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestUsageLogRepository_GetRequestMetadataByUsageLogIDs(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newUsageLogRepositoryWithSQL(nil, db)

	now := time.Date(2026, 12, 3, 2, 30, 0, 0, time.UTC)
	mock.ExpectQuery(regexp.QuoteMeta("WHERE usage_log_id = ANY($1)")).
		WithArgs(pq.Array([]int64{10, 20})).
		WillReturnRows(sqlmock.NewRows([]string{
			"usage_log_id",
			"request_id",
			"is_compact",
			"compact_mode",
			"compact_session_key",
			"pre_compact_context_bytes",
			"post_compact_context_bytes",
			"message_count",
			"system_chars",
			"tools_count",
			"tools_chars",
			"request_body_bytes",
			"prompt_preview",
			"created_at",
		}).AddRow(
			int64(10),
			"req-10",
			true,
			service.CompactModeBodySignal,
			"sess-10",
			12000,
			3400,
			8,
			512,
			3,
			1024,
			12000,
			"summarize context",
			now,
		))

	got, err := repo.GetRequestMetadataByUsageLogIDs(context.Background(), []int64{10, 0, -1, 10, 20})
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Contains(t, got, int64(10))
	require.NotContains(t, got, int64(20))

	meta := got[10]
	require.True(t, meta.IsCompact)
	require.Equal(t, service.CompactModeBodySignal, meta.CompactMode)
	require.Equal(t, "sess-10", meta.CompactSessionKey)
	require.Equal(t, 12000, meta.PreCompactContextBytes)
	require.Equal(t, 3400, meta.PostCompactContextBytes)
	require.Equal(t, 8, meta.MessageCount)
	require.Equal(t, 512, meta.SystemChars)
	require.Equal(t, 3, meta.ToolsCount)
	require.Equal(t, 1024, meta.ToolsChars)
	require.Equal(t, 12000, meta.RequestBodyBytes)
	require.Equal(t, "summarize context", meta.PromptPreview)
	require.Equal(t, now, meta.CreatedAt)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestInsertUsageRequestMetadataBatch(t *testing.T) {
	db, mock := newSQLMock(t)

	now := time.Date(2026, 12, 3, 2, 30, 0, 0, time.UTC)
	mock.ExpectExec(`(?s)INSERT INTO usage_request_metadata.*ON CONFLICT \(usage_log_id\) DO NOTHING`).
		WithArgs(
			int64(42),
			"req-42",
			true,
			service.CompactModeEndpoint,
			"sess-42",
			8000,
			2000,
			5,
			200,
			2,
			600,
			8000,
			"hello world",
			now,
		).
		WillReturnResult(sqlmock.NewResult(0, 1))

	err := insertUsageRequestMetadataBatch(context.Background(), db, []*service.UsageRequestMetadata{
		{
			UsageLogID:              42,
			RequestID:               "req-42",
			IsCompact:               true,
			CompactMode:             service.CompactModeEndpoint,
			CompactSessionKey:       "sess-42",
			PreCompactContextBytes:  8000,
			PostCompactContextBytes: 2000,
			MessageCount:            5,
			SystemChars:             200,
			ToolsCount:              2,
			ToolsChars:              600,
			RequestBodyBytes:        8000,
			PromptPreview:           "  hello\nworld  ",
			CreatedAt:               now,
		},
	})
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUsageCleanupRepository_DeleteExpiredUsageRequestMetadataBatch(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newUsageCleanupRepositoryWithSQL(nil, db)

	cutoff := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	mock.ExpectExec(`(?s)WITH expired AS.*FROM usage_request_metadata\s+WHERE created_at < \$1\s+ORDER BY created_at ASC\s+LIMIT \$2.*DELETE FROM usage_request_metadata`).
		WithArgs(cutoff, 2000).
		WillReturnResult(sqlmock.NewResult(0, 123))

	deleted, err := repo.DeleteExpiredUsageRequestMetadataBatch(context.Background(), cutoff, 2000)
	require.NoError(t, err)
	require.Equal(t, int64(123), deleted)
	require.NoError(t, mock.ExpectationsWereMet())
}
