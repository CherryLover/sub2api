package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUsageRequestMetadataMigration(t *testing.T) {
	content, err := FS.ReadFile("249_usage_request_metadata.sql")
	require.NoError(t, err)

	sql := strings.Join(strings.Fields(string(content)), " ")
	require.Contains(t, sql, "CREATE TABLE IF NOT EXISTS usage_request_metadata")
	require.Contains(t, sql, "usage_log_id BIGINT PRIMARY KEY")
	require.Contains(t, sql, "request_id VARCHAR(128) NOT NULL DEFAULT ''")
	require.Contains(t, sql, "is_compact BOOLEAN NOT NULL DEFAULT FALSE")
	require.Contains(t, sql, "compact_mode VARCHAR(32) NOT NULL DEFAULT ''")
	require.Contains(t, sql, "compact_session_key VARCHAR(128) NOT NULL DEFAULT ''")
	require.Contains(t, sql, "pre_compact_context_bytes INT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "post_compact_context_bytes INT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "message_count INT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "system_chars INT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "tools_count INT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "tools_chars INT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "request_body_bytes INT NOT NULL DEFAULT 0")
	require.Contains(t, sql, "prompt_preview TEXT NOT NULL DEFAULT ''")
	require.Contains(t, sql, "created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()")
	require.Contains(t, sql, "CREATE INDEX IF NOT EXISTS idx_usage_request_metadata_created_at ON usage_request_metadata (created_at)")
	require.Contains(t, sql, "CREATE INDEX IF NOT EXISTS idx_usage_request_metadata_request_id ON usage_request_metadata (request_id) WHERE request_id <> ''")
}
