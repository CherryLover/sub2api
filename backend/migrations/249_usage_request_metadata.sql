-- Independent table storing structured per-request metadata, remote compaction
-- signals, and safely truncated prompt previews (7-day rolling retention).
CREATE TABLE IF NOT EXISTS usage_request_metadata (
    usage_log_id BIGINT PRIMARY KEY,
    request_id VARCHAR(128) NOT NULL DEFAULT '',
    is_compact BOOLEAN NOT NULL DEFAULT FALSE,
    compact_mode VARCHAR(32) NOT NULL DEFAULT '',
    compact_session_key VARCHAR(128) NOT NULL DEFAULT '',
    pre_compact_context_bytes INT NOT NULL DEFAULT 0,
    post_compact_context_bytes INT NOT NULL DEFAULT 0,
    message_count INT NOT NULL DEFAULT 0,
    system_chars INT NOT NULL DEFAULT 0,
    tools_count INT NOT NULL DEFAULT 0,
    tools_chars INT NOT NULL DEFAULT 0,
    request_body_bytes INT NOT NULL DEFAULT 0,
    prompt_preview TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_usage_request_metadata_created_at
    ON usage_request_metadata (created_at);

CREATE INDEX IF NOT EXISTS idx_usage_request_metadata_request_id
    ON usage_request_metadata (request_id)
    WHERE request_id <> '';
