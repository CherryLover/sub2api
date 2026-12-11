package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGrokQuotaObservationsMigration(t *testing.T) {
	content, err := FS.ReadFile("252_grok_quota_observations.sql")
	require.NoError(t, err)

	sql := strings.Join(strings.Fields(string(content)), " ")
	require.Contains(t, sql, "CREATE TABLE IF NOT EXISTS grok_quota_observations")
	require.Contains(t, sql, "id BIGSERIAL PRIMARY KEY")
	require.Contains(t, sql, "account_id BIGINT NOT NULL")
	require.Contains(t, sql, "observed_at TIMESTAMPTZ NOT NULL")
	require.Contains(t, sql, "status_code INT NOT NULL DEFAULT 0")
	for _, col := range []string{"requests_limit", "requests_remaining", "tokens_limit", "tokens_remaining", "request_tokens"} {
		require.Contains(t, sql, col+" BIGINT,", "nullable column %s", col)
	}
	require.Contains(t, sql, "plan TEXT,")
	require.Contains(t, sql, "headers JSONB NOT NULL DEFAULT '{}'::jsonb")
	require.Contains(t, sql, "source TEXT NOT NULL")
	require.Contains(t, sql, "CREATE INDEX IF NOT EXISTS idx_grok_quota_observations_account_observed ON grok_quota_observations (account_id, observed_at)")
	require.Contains(t, sql, "CREATE INDEX IF NOT EXISTS idx_grok_quota_observations_observed ON grok_quota_observations (observed_at)")
}
