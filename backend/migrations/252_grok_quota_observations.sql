-- Grok 额度观测原始流水：每条记录是一次上游响应（或探测）携带的额度快照。
-- 只做数据采集，不参与调度；用于事后推断窗口长度、重置行为与按模型的消耗曲线。
-- 2xx 响应按 (account_id, model) 采样写入，错误响应全量写入；保留 30 天，由后台 worker 每日清理。
CREATE TABLE IF NOT EXISTS grok_quota_observations (
    id BIGSERIAL PRIMARY KEY,
    account_id BIGINT NOT NULL,
    model TEXT NOT NULL DEFAULT '',
    observed_at TIMESTAMPTZ NOT NULL,
    status_code INT NOT NULL DEFAULT 0,
    requests_limit BIGINT,
    requests_remaining BIGINT,
    tokens_limit BIGINT,
    tokens_remaining BIGINT,
    plan TEXT,
    request_tokens BIGINT,
    headers JSONB NOT NULL DEFAULT '{}'::jsonb,
    message TEXT,
    source TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_grok_quota_observations_account_observed
    ON grok_quota_observations (account_id, observed_at);

CREATE INDEX IF NOT EXISTS idx_grok_quota_observations_observed
    ON grok_quota_observations (observed_at);
