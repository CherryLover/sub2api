package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAccountQuotaWindowHistoryMigration(t *testing.T) {
	content, err := FS.ReadFile("250_account_quota_window_history.sql")
	require.NoError(t, err)

	sql := strings.Join(strings.Fields(string(content)), " ")
	require.Contains(t, sql, "CREATE TABLE IF NOT EXISTS account_quota_window_history")
	require.Contains(t, sql, "id BIGSERIAL PRIMARY KEY")
	require.Contains(t, sql, "account_id BIGINT NOT NULL")
	require.Contains(t, sql, "platform VARCHAR(32) NOT NULL")
	require.Contains(t, sql, "window_type VARCHAR(16) NOT NULL")
	require.Contains(t, sql, "window_start TIMESTAMPTZ NOT NULL")
	require.Contains(t, sql, "window_end TIMESTAMPTZ NOT NULL")
	require.Contains(t, sql, "peak_utilization DOUBLE PRECISION NOT NULL DEFAULT 0")
	require.Contains(t, sql, "last_utilization DOUBLE PRECISION NOT NULL DEFAULT 0")
	require.Contains(t, sql, "pause_triggered BOOLEAN NOT NULL DEFAULT FALSE")
	require.Contains(t, sql, "total_requests BIGINT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "total_tokens BIGINT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "input_tokens BIGINT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "output_tokens BIGINT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "cache_read_tokens BIGINT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "cache_creation_tokens BIGINT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "total_cost DOUBLE PRECISION NOT NULL DEFAULT 0")
	require.Contains(t, sql, "total_user_cost DOUBLE PRECISION NOT NULL DEFAULT 0")
	require.Contains(t, sql, "model_breakdown JSONB NOT NULL DEFAULT '[]'::jsonb")
	require.Contains(t, sql, "status VARCHAR(16) NOT NULL DEFAULT 'active'")
	require.Contains(t, sql, "settled_at TIMESTAMPTZ")
	require.Contains(t, sql, "created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()")
	require.Contains(t, sql, "updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()")
	require.Contains(t, sql, "UNIQUE (account_id, window_type, window_end)")
	require.Contains(t, sql, "CREATE INDEX IF NOT EXISTS idx_account_quota_window_history_lookup ON account_quota_window_history (account_id, window_type, window_end DESC)")
	require.Contains(t, sql, "CREATE INDEX IF NOT EXISTS idx_account_quota_window_history_active ON account_quota_window_history (status, window_end) WHERE status = 'active'")
}
