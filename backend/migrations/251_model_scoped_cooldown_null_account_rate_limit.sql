-- Model-scoped cooldown: account-level rate limiting no longer exists.
-- Every upstream throttle (429 / 529 / 5xx overloaded) now cools only the
-- (account, model) pair via accounts.extra.model_rate_limits, and the legacy
-- account-wide columns are neither written nor read for scheduling anymore.
-- NULL them so no stale value can resurface in any view; the columns stay in
-- the schema (deprecated) until the ent schema is regenerated.
UPDATE accounts
SET rate_limited_at = NULL,
    rate_limit_reset_at = NULL,
    overload_until = NULL
WHERE rate_limited_at IS NOT NULL
   OR rate_limit_reset_at IS NOT NULL
   OR overload_until IS NOT NULL;

COMMENT ON COLUMN accounts.rate_limited_at IS 'DEPRECATED: account-level rate limit removed; see extra.model_rate_limits';
COMMENT ON COLUMN accounts.rate_limit_reset_at IS 'DEPRECATED: account-level rate limit removed; see extra.model_rate_limits';
COMMENT ON COLUMN accounts.overload_until IS 'DEPRECATED: account-level overload removed; see extra.model_rate_limits';
