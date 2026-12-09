import { describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'

import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'

import type { RoutingDiagnosis } from '@/types'
import {
  ATTRIBUTION_RULES,
  type AttributionSource,
  attemptErrorKind,
  attributionRuleLabel,
  diagnosisSummary,
  extractErrorMessage,
  formatRecoverRelative,
  groupAccountRows,
  isProblemRow,
  localizedSummary,
  prettyRaw,
  resolveAttribution,
  summaryBody
} from '../errorDiagnosis'
import { routingReasonLabel } from '../routingLabels'
import { groupAccountsDiagnosisFixture } from '@/components/admin/usage/__tests__/routingFixtures'

const t = (key: string, params?: Record<string, unknown>) => (params ? `${key}:${JSON.stringify(params)}` : key)

function source(extra: Partial<AttributionSource> = {}): AttributionSource {
  return { phase: 'upstream', error_owner: 'provider', status_code: 502, message: 'boom', ...extra } as AttributionSource
}

describe('resolveAttribution', () => {
  it('prefers backend fields and fills only the missing ones', () => {
    const r = resolveAttribution(source({
      upstream_status_code: 503,
      message: '{"error":{"message":"bad gateway"}}',
      attribution: { category: 'upstream_error', rule: 'upstream_5xx', client_status: 502 }
    }))
    expect(r).toMatchObject({
      category: 'upstream_error',
      rule: 'upstream_5xx',
      clientStatus: 502,
      upstreamStatus: 503,
      summary: 'bad gateway',
      derived: false
    })
  })

  it('ignores an unknown backend category and derives one instead', () => {
    expect(resolveAttribution(source({ status_code: 429, attribution: { category: 'mystery' } })).category).toBe('upstream_rate_limit')
  })

  it('follows the contract rule order', () => {
    const cat = (extra: Partial<AttributionSource>) => resolveAttribution(source(extra)).category
    expect(cat({ error_owner: 'client', status_code: 503 })).toBe('client_error')
    expect(cat({ status_code: 404 })).toBe('client_error')
    expect(cat({ phase: 'routing', status_code: 429 })).toBe('gateway_no_account')
    expect(cat({ phase: 'internal', status_code: 503, message: 'no available OpenAI accounts' })).toBe('gateway_no_account')
    expect(cat({ phase: 'internal', status_code: 503, error_reason: 'quota_auto_pause_7d' })).toBe('upstream_rate_limit')
    expect(cat({ phase: 'internal', status_code: 504 })).toBe('upstream_error')
    expect(cat({ phase: 'internal', status_code: 500 })).toBe('internal')
  })

  it('derives the rule from the routing reason, then the upstream status, then the client status', () => {
    expect(resolveAttribution(source({ error_reason: 'empty_pool' })).rule).toBe('empty_pool')
    expect(resolveAttribution(source({ upstream_status_code: 429 })).rule).toBe('upstream_429')
    expect(resolveAttribution(source({ upstream_status_code: 503 })).rule).toBe('upstream_5xx')
    expect(resolveAttribution(source({ upstream_status_code: 418 })).rule).toBe('upstream_4xx')
    expect(resolveAttribution(source({ status_code: 500 })).rule).toBe('http_500')
  })

  it('matches the backend: upstream-reported 401/402/403/404 are upstream errors, only 400/413/422 blame the client', () => {
    const r = (upstream: number, extra: Partial<AttributionSource> = {}) => {
      const a = resolveAttribution(source({ upstream_status_code: upstream, ...extra }))
      return [a.category, a.rule]
    }
    expect(r(401)).toEqual(['upstream_error', 'upstream_auth'])
    expect(r(403, { phase: 'account_auth', error_owner: '' })).toEqual(['upstream_error', 'upstream_auth'])
    expect(r(402)).toEqual(['upstream_error', 'upstream_payment_required'])
    expect(r(404, { phase: 'internal' })).toEqual(['upstream_error', 'upstream_not_found'])
    expect(r(418)).toEqual(['upstream_error', 'upstream_4xx'])
    expect(r(400)).toEqual(['client_error', 'invalid_request'])
    expect(r(413)).toEqual(['client_error', 'request_too_large'])
    expect(r(422)).toEqual(['client_error', 'invalid_request'])
    // 状态码不是上游报出的（网关自身鉴权）：仍按客户端状态码归咎客户端
    expect(r(401, { phase: 'auth', error_owner: 'platform', status_code: 401 })).toEqual(['client_error', 'unauthorized'])
  })

  it('picks the raw response by priority', () => {
    const diag = { pool_size: 0, candidates: [], raw: 'diag raw' } as RoutingDiagnosis
    const base = source({ routing_diagnosis: diag, error_body: 'body', upstream_error_detail: 'detail' })
    expect(resolveAttribution({ ...base, attribution: { category: 'internal', raw_response: 'backend raw' } }).raw).toBe('backend raw')
    expect(resolveAttribution(base).raw).toBe('detail')
    expect(resolveAttribution({ ...base, upstream_error_detail: '' }).raw).toBe('body')
    expect(resolveAttribution({ ...base, upstream_error_detail: '', error_body: '' }).raw).toBe('diag raw')
    expect(resolveAttribution(source()).raw).toBe('boom')
  })
})

describe('attribution rule labels', () => {
  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh, en } })
  const tr = i18n.global.t as unknown as (key: string, params?: Record<string, unknown>) => string
  const label = (rule: string) => attributionRuleLabel(tr, rule, (code) => routingReasonLabel(tr, code))

  it.each(['zh', 'en'] as const)('labels every backend rule code in %s', (locale) => {
    i18n.global.locale.value = locale
    for (const rule of ATTRIBUTION_RULES) {
      expect(label(rule), rule).not.toContain('admin.ops')
      expect(label(rule), rule).not.toBe(rule)
    }
  })

  it('covers every rule code in the backend table (ops_error_attribution.go)', () => {
    const backendRules = [
      'invalid_request', 'unauthorized', 'payment_required', 'forbidden', 'not_found', 'request_too_large', 'client_rate_limit',
      'no_available_account',
      'upstream_429', 'upstream_overloaded', 'upstream_quota', 'concurrency_full',
      'upstream_timeout', 'upstream_network', 'upstream_auth', 'upstream_payment_required', 'upstream_not_found',
      'upstream_4xx', 'upstream_5xx', 'upstream_error',
      'internal_error'
    ]
    expect(ATTRIBUTION_RULES).toEqual(expect.arrayContaining(backendRules))
    i18n.global.locale.value = 'zh'
    expect(label('upstream_auth')).toBe('上游凭证失效或无权限（401/403）')
    expect(label('upstream_payment_required')).toBe('上游余额或计费问题（402）')
    expect(label('upstream_not_found')).toBe('上游模型或接口不存在（404）')
    expect(label('upstream_4xx')).toBe('其余上游 4xx')
    i18n.global.locale.value = 'en'
    expect(label('upstream_4xx')).toBe('Other upstream 4xx')
  })

  it('falls back to routing reason labels for scheduler codes used as rules', () => {
    i18n.global.locale.value = 'zh'
    expect(label('model_not_supported')).toBe('没有账号支持该模型')
    expect(label('not_evaluated')).toBe('账号正常，本次选号未评估')
    expect(label('brand_new_rule')).toBe('brand_new_rule')
  })
})

describe('attribution summary', () => {
  it('strips the 「标签（规则码）：」 head and keeps the error body', () => {
    expect(summaryBody('上游限流（upstream_429）：rate limited')).toBe('rate limited')
    expect(summaryBody('网关选号失败（quota_auto_pause_5h）：no available accounts：x')).toBe('no available accounts：x')
    expect(summaryBody('网关内部错误（internal_error）')).toBe('')
    expect(summaryBody('plain upstream message (with parens)')).toBe('plain upstream message (with parens)')
    expect(summaryBody(undefined)).toBe('')
  })

  it('uses the backend sentence in Chinese and the body elsewhere', () => {
    const s = '上游异常（upstream_5xx）：bad gateway'
    expect(localizedSummary(s, 'zh')).toBe(s)
    expect(localizedSummary(s, 'zh-CN')).toBe(s)
    expect(localizedSummary(s, 'en')).toBe('bad gateway')
  })
})

describe('groupAccountRows', () => {
  it('derives stages from legacy candidates', () => {
    const rows = groupAccountRows({
      pool_size: 4,
      candidates: [
        { account_id: 1, account_name: 'rejected', reason: 'model_not_supported', load_current: 0, load_max: 1 },
        { account_id: 2, account_name: 'eligible', load_current: 0, load_max: 1 },
        { account_id: 3, account_name: 'tried', reason: 'excluded', load_current: 0, load_max: 1 },
        { account_id: 4, account_name: 'chosen', chosen: true, load_current: 0, load_max: 1 }
      ],
      attempts: [{ attempt: 1, account_id: 3, account_name: 'tried', status_code: 502, duration_ms: 10 }]
    })
    expect(rows.map((r) => [r.name, r.stage])).toEqual([
      ['chosen', 'chosen'],
      ['tried', 'tried'],
      ['eligible', 'eligible'],
      ['rejected', 'rejected']
    ])
    expect(rows.find((r) => r.id === 3)?.attempts).toEqual([1])
    expect(rows.filter(isProblemRow).map((r) => r.id)).toEqual([3, 1])
  })

  it('uses group_accounts and fills attempt numbers from the attempt list', () => {
    const rows = groupAccountRows(groupAccountsDiagnosisFixture)
    expect(rows).toHaveLength(10)
    expect(rows.find((r) => r.id === 21)?.attempts).toEqual([1])
    expect(rows.find((r) => r.id === 22)?.attempts).toEqual([2])
    expect(rows.find((r) => r.id === 25)?.reasonDetail).toBe('上游 401 invalid x-api-key')
  })

  it('treats not_selected candidates as eligible, like the backend', () => {
    const rows = groupAccountRows({
      pool_size: 2,
      candidates: [
        { account_id: 1, account_name: 'idle', reason: 'not_selected', load_current: 3, load_max: 5 },
        { account_id: 2, account_name: 'full', reason: 'capacity_full', load_current: 5, load_max: 5 }
      ]
    })
    expect(rows.map((r) => [r.id, r.stage])).toEqual([[1, 'eligible'], [2, 'rejected']])
    expect(rows.filter(isProblemRow).map((r) => r.id)).toEqual([2])
  })

  it('does not count healthy not_evaluated members as problem accounts', () => {
    const rows = groupAccountRows({
      pool_size: 1,
      candidates: null,
      group_accounts: [
        { account_id: 1, account_name: 'skipped', stage: 'not_in_pool', reason: 'not_evaluated' },
        { account_id: 2, account_name: 'broken', stage: 'not_in_pool', reason: 'account_status_error' }
      ]
    })
    expect(rows.filter(isProblemRow).map((r) => r.id)).toEqual([2])
  })

  it('keeps a partial snapshot as is and never falls back to candidates', () => {
    const candidates = [{ account_id: 9, account_name: 'healthy', load_current: 0, load_max: 1 }]
    const partial = (group_accounts: RoutingDiagnosis['group_accounts']): RoutingDiagnosis => ({
      pool_size: 3, candidates, group_accounts, group_accounts_partial: true
    })
    expect(groupAccountRows(partial([{ account_id: 1, stage: 'tried' }])).map((r) => r.id)).toEqual([1])
    expect(groupAccountRows(partial([]))).toEqual([])
    expect(groupAccountRows(partial(undefined))).toEqual([])
  })

  it('returns nothing for a missing diagnosis', () => {
    expect(groupAccountRows(null)).toEqual([])
  })
})

describe('diagnosisSummary', () => {
  it('prefers the backend summary', () => {
    const rows = groupAccountRows(groupAccountsDiagnosisFixture)
    expect(diagnosisSummary(groupAccountsDiagnosisFixture, rows)).toEqual({ total: 10, inPool: 5, eligible: 3, tried: 2 })
  })

  it('derives counts from rows when the summary is missing', () => {
    const diag = { ...groupAccountsDiagnosisFixture, summary: null }
    expect(diagnosisSummary(diag, groupAccountRows(diag))).toEqual({ total: 10, inPool: 5, eligible: 3, tried: 2 })
    expect(diagnosisSummary({ pool_size: 3, candidates: [] }, [])).toEqual({ total: 3, inPool: 3, eligible: 0, tried: 0 })
  })

  it('counts eligible as eligible+tried+chosen and tried as tried+chosen, matching the backend', () => {
    const diag: RoutingDiagnosis = {
      pool_size: 5,
      candidates: null,
      group_accounts: [
        { account_id: 1, stage: 'chosen' },
        { account_id: 2, stage: 'tried' },
        { account_id: 3, stage: 'eligible' },
        { account_id: 4, stage: 'rejected', reason: 'concurrency_full' },
        { account_id: 5, stage: 'not_in_pool', reason: 'not_evaluated' }
      ]
    }
    expect(diagnosisSummary(diag, groupAccountRows(diag))).toEqual({ total: 5, inPool: 4, eligible: 3, tried: 2 })
  })
})

describe('formatting helpers', () => {
  const now = Date.parse('2026-12-09T09:00:00Z')

  it('formats recover time relative to now', () => {
    expect(formatRecoverRelative(t, null, now)).toBe('')
    expect(formatRecoverRelative(t, 'not-a-date', now)).toBe('')
    expect(formatRecoverRelative(t, '2026-12-09T08:00:00Z', now)).toBe('admin.ops.errorDiagnosis.recover.passed')
    expect(formatRecoverRelative(t, '2026-12-09T09:00:30Z', now)).toBe('admin.ops.errorDiagnosis.recover.inMinutes:{"n":1}')
    expect(formatRecoverRelative(t, '2026-12-09T10:30:00Z', now)).toBe('admin.ops.errorDiagnosis.recover.inHours:{"n":2}')
    expect(formatRecoverRelative(t, '2026-12-12T09:00:00Z', now)).toBe('admin.ops.errorDiagnosis.recover.inDays:{"n":3}')
  })

  it('infers the attempt error kind when the backend did not send one', () => {
    const a = { attempt: 1, account_id: 1, account_name: 'a', duration_ms: 1 }
    expect(attemptErrorKind({ ...a, status_code: 502, error_kind: 'timeout' })).toBe('timeout')
    expect(attemptErrorKind({ ...a, status_code: 200 })).toBe('')
    expect(attemptErrorKind({ ...a, status_code: 0 })).toBe('network')
    expect(attemptErrorKind({ ...a, status_code: 429 })).toBe('rate_limit')
    expect(attemptErrorKind({ ...a, status_code: 500 })).toBe('upstream_error')
  })

  it('extracts a one-line message and pretty prints JSON', () => {
    expect(extractErrorMessage('{"error":{"message":"x"}}')).toBe('x')
    expect(extractErrorMessage('{"detail":"d"}')).toBe('d')
    expect(extractErrorMessage('a'.repeat(250))).toHaveLength(201)
    expect(extractErrorMessage(undefined)).toBe('')
    expect(prettyRaw('{"a":1}')).toBe('{\n  "a": 1\n}')
    expect(prettyRaw('plain text')).toBe('plain text')
  })
})
