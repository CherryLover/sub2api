-- Persistent history of 5h / 7d quota windows for supported upstream accounts
-- (initially OpenAI OAuth and Anthropic OAuth / SetupToken), recording peak
-- utilization, pause triggers, aggregated usage, and per-model breakdowns.
CREATE TABLE IF NOT EXISTS account_quota_window_history (
    id BIGSERIAL PRIMARY KEY,
    account_id BIGINT NOT NULL,
    platform VARCHAR(32) NOT NULL,
    window_type VARCHAR(16) NOT NULL,
    window_start TIMESTAMPTZ NOT NULL,
    window_end TIMESTAMPTZ NOT NULL,
    peak_utilization DOUBLE PRECISION NOT NULL DEFAULT 0,
    last_utilization DOUBLE PRECISION NOT NULL DEFAULT 0,
    pause_triggered BOOLEAN NOT NULL DEFAULT FALSE,
    total_requests BIGINT NOT NULL DEFAULT 0,
    total_tokens BIGINT NOT NULL DEFAULT 0,
    input_tokens BIGINT NOT NULL DEFAULT 0,
    output_tokens BIGINT NOT NULL DEFAULT 0,
    cache_read_tokens BIGINT NOT NULL DEFAULT 0,
    cache_creation_tokens BIGINT NOT NULL DEFAULT 0,
    total_cost DOUBLE PRECISION NOT NULL DEFAULT 0,
    total_user_cost DOUBLE PRECISION NOT NULL DEFAULT 0,
    model_breakdown JSONB NOT NULL DEFAULT '[]'::jsonb,
    status VARCHAR(16) NOT NULL DEFAULT 'active',
    settled_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (account_id, window_type, window_end)
);

CREATE INDEX IF NOT EXISTS idx_account_quota_window_history_lookup
    ON account_quota_window_history (account_id, window_type, window_end DESC);

CREATE INDEX IF NOT EXISTS idx_account_quota_window_history_active
    ON account_quota_window_history (status, window_end)
    WHERE status = 'active';
