-- Grok 额度观测：request_tokens 一直为 NULL（响应头到达时消耗尚不可知），删除；
-- 改记 request_id（与 usage_logs.request_id 同口径：client:<id> / local:<id> / 上游 x-request-id），
-- 需要单次消耗时直接 JOIN usage_logs。表只保留 30 天且采样写入，体量小，事务内建索引即可。
ALTER TABLE grok_quota_observations DROP COLUMN IF EXISTS request_tokens;
ALTER TABLE grok_quota_observations ADD COLUMN IF NOT EXISTS request_id TEXT;

CREATE INDEX IF NOT EXISTS idx_grok_quota_observations_request_id
    ON grok_quota_observations (request_id)
    WHERE request_id IS NOT NULL;
