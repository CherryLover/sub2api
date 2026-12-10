// 模型级冷却（MSC）契约下的诊断样例：group_accounts 带 checks / 额度 / 排队 / 冷却，attempts 带等待与响应头
import type { RoutingDiagnosis } from '@/types'

export const MSC_NOW = '2026-12-10T03:15:17Z'

const ok = { status_ok: true, quota_limited: false, quota_ok: true, model_supported: true, model_cooldown: false, has_slot: true }

export const mscDiagnosisFixture: RoutingDiagnosis = {
  group_id: 3,
  group_name: 'Codex',
  model: 'gpt-5.5',
  pool_size: 3,
  reason: 'excluded',
  summary: { total: 4, in_pool: 3, eligible: 2, tried: 2, waiting: 3 },
  candidates: [],
  group_accounts: [
    {
      account_id: 31, account_name: 'g3', platform: 'openai', status: 'active', schedulable: true,
      stage: 'rejected', reason: 'model_not_supported', load_current: 0, load_max: 4, load_waiting: 0,
      checks: { ...ok, model_supported: false }
    },
    {
      account_id: 29, account_name: 'g2', platform: 'openai', status: 'active', schedulable: true,
      stage: 'tried', reason: 'excluded', load_current: 4, load_max: 4, load_waiting: 2,
      quota_5h_used_pct: 42.4, quota_7d_used_pct: 88,
      cooldown_until: '2026-12-10T03:19:22Z', cooldown_reason: 'upstream_502_overloaded',
      checks: { ...ok, quota_limited: true, model_cooldown: true, has_slot: false }
    },
    {
      account_id: 32, account_name: 'g4', platform: 'openai', status: 'error', schedulable: false,
      stage: 'not_in_pool', reason: 'account_status_error', load_current: 0, load_max: 4,
      checks: { ...ok, status_ok: false }
    },
    {
      account_id: 28, account_name: 'g1', platform: 'openai', status: 'active', schedulable: true,
      stage: 'tried', reason: 'excluded', load_current: 1, load_max: 4, load_waiting: 1,
      cooldown_until: '2026-12-10T03:15:22Z', cooldown_reason: 'upstream_429',
      checks: { ...ok, model_cooldown: true }
    }
  ],
  attempts: [
    {
      attempt: 1, account_id: 28, account_name: 'g1', status_code: 429, duration_ms: 640, next: 'switch',
      error_kind: 'rate_limit', upstream_message: 'Rate limit reached',
      retry_after_source: 'default', cooldown_model: 'gpt-5.5', cooldown_until: '2026-12-10T03:15:22Z'
    },
    {
      attempt: 2, account_id: 29, account_name: 'g2', status_code: 502, duration_ms: 1200, next: 'give_up',
      error_kind: 'upstream_error', upstream_message: 'server_is_overloaded',
      retry_after_seconds: 245, retry_after_source: 'header:retry-after',
      cooldown_model: 'gpt-5.5', cooldown_until: '2026-12-10T03:19:22Z',
      upstream_headers: { 'retry-after': '245', 'x-request-id': 'req_abc', authorization: '[redacted]' }
    }
  ]
}
