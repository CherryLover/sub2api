// 调度可视化单测共用的诊断 / 选号样例
import type { RoutingDiagnosis, RoutingInfo } from '@/types'

export const diagnosisFixture: RoutingDiagnosis = {
  group_id: 3,
  group_name: 'Composite',
  model: 'gpt-6.1-sol',
  pool_size: 4,
  reason: 'model_not_supported',
  raw: 'no available OpenAI accounts supporting model: gpt-6.1-sol (pool=4, filtered: model_not_supported=2 not_schedulable=1 platform_mismatch=1)',
  candidates: [
    { account_id: 1, account_name: 'g1.jacobs', checks: { platform: true, schedulable: true, quota: true, model: false }, reason: 'model_not_supported', load_current: 3, load_max: 10 },
    { account_id: 2, account_name: 'biz-jianghongbo', checks: { platform: true, schedulable: true, quota: true, model: false }, reason: 'model_not_supported', load_current: 6, load_max: 10 },
    { account_id: 3, account_name: 'biz-jacobs', checks: { platform: true, schedulable: false }, reason: 'not_schedulable', recover_at: '2026-11-11T09:36:00Z', load_current: 0, load_max: 10 },
    { account_id: 4, account_name: 'ds-api', checks: { platform: false }, reason: 'platform_mismatch', load_current: 1, load_max: 10 }
  ]
}

export const attemptsDiagnosisFixture: RoutingDiagnosis = {
  group_name: 'OpenAI',
  model: 'gpt-5.6-luna',
  pool_size: 2,
  reason: 'excluded',
  candidates: [
    { account_id: 11, account_name: 'biz-jianghongbo', checks: { platform: true, schedulable: true }, reason: 'excluded', load_current: 0, load_max: 10 },
    { account_id: 12, account_name: 'g1.jacobs', checks: { platform: true, schedulable: true }, reason: 'excluded', load_current: 0, load_max: 10 }
  ],
  attempts: [
    { attempt: 1, account_id: 11, account_name: 'biz-jianghongbo', status_code: 502, duration_ms: 3100, next: 'switch' },
    { attempt: 2, account_id: 12, account_name: 'g1.jacobs', status_code: 502, duration_ms: 2400, next: 'give_up' }
  ]
}

export const loadBalanceInfoFixture: RoutingInfo = {
  method: 'load_balance',
  candidate_count: 3,
  candidates: [
    { account_id: 2, account_name: 'biz-jianghongbo', load_current: 6, load_max: 10 },
    { account_id: 3, account_name: 'biz-jacobs', reason: 'not_schedulable', load_current: 0, load_max: 10 },
    { account_id: 1, account_name: 'g1.jacobs', chosen: true, load_current: 3, load_max: 10 }
  ]
}

export const switchedInfoFixture: RoutingInfo = {
  method: 'load_balance',
  candidate_count: 2,
  attempts: [
    { attempt: 1, account_id: 1, account_name: 'g1.jacobs', status_code: 502, duration_ms: 8200, next: 'switch' },
    { attempt: 2, account_id: 2, account_name: 'biz-jianghongbo', status_code: 200, duration_ms: 2650 }
  ]
}

// 新契约：分组全量账号快照 + 漏斗计数 + 尝试失败类型 / 上游消息（乱序给出，验证按 stage 排序）
export const groupAccountsDiagnosisFixture: RoutingDiagnosis = {
  group_id: 7,
  group_name: 'Claude-Max',
  model: 'claude-opus-5',
  pool_size: 4,
  reason: 'excluded',
  summary: { total: 10, in_pool: 5, eligible: 3, tried: 2 },
  candidates: [
    { account_id: 21, account_name: 'max-a', reason: 'excluded', load_current: 2, load_max: 5 },
    { account_id: 22, account_name: 'max-b', reason: 'excluded', load_current: 1, load_max: 5 }
  ],
  group_accounts: [
    { account_id: 25, account_name: 'max-e', platform: 'anthropic', status: 'error', schedulable: false, stage: 'not_in_pool', reason: 'account_status_error', reason_detail: '上游 401 invalid x-api-key' },
    { account_id: 23, account_name: 'max-c', platform: 'anthropic', status: 'active', schedulable: true, stage: 'rejected', reason: 'quota_auto_pause_5h', recover_at: '2026-12-09T10:00:00Z', load_current: 0, load_max: 5 },
    { account_id: 21, account_name: 'max-a', platform: 'anthropic', status: 'active', schedulable: true, stage: 'tried', reason: 'excluded', load_current: 2, load_max: 5, attempts: [1] },
    { account_id: 26, account_name: 'max-f', platform: 'anthropic', status: 'disabled', schedulable: false, stage: 'not_in_pool', reason: 'account_disabled' },
    { account_id: 30, account_name: 'max-j', platform: 'anthropic', status: 'active', schedulable: true, stage: 'eligible', load_current: 4, load_max: 5 },
    { account_id: 24, account_name: 'max-d', platform: 'anthropic', status: 'active', schedulable: true, stage: 'rejected', reason: 'concurrency_full', load_current: 5, load_max: 5 },
    { account_id: 27, account_name: 'max-g', platform: 'anthropic', status: 'active', schedulable: false, stage: 'not_in_pool', reason: 'not_schedulable' },
    { account_id: 22, account_name: 'max-b', platform: 'anthropic', status: 'active', schedulable: true, stage: 'tried', reason: 'excluded', load_current: 1, load_max: 5 },
    { account_id: 28, account_name: 'max-h', platform: 'anthropic', status: 'active', schedulable: true, stage: 'not_in_pool', reason: 'temp_unschedulable', recover_at: '2026-12-09T12:30:00Z' },
    { account_id: 29, account_name: 'max-i', platform: 'anthropic', status: 'active', schedulable: true, stage: 'not_in_pool', reason: 'rate_limited', recover_at: '2026-12-11T09:35:00Z' }
  ],
  attempts: [
    {
      attempt: 1, account_id: 21, account_name: 'max-a', status_code: 429, duration_ms: 820, next: 'switch',
      error_kind: 'rate_limit', upstream_message: 'Number of request tokens has exceeded your per-minute rate limit'
    },
    {
      attempt: 2, account_id: 22, account_name: 'max-b', status_code: 0, duration_ms: 30000, next: 'give_up',
      error_kind: 'timeout', upstream_message: 'context deadline exceeded'
    }
  ]
}
