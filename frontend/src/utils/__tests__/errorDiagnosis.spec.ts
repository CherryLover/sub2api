import { describe, expect, it } from 'vitest'

import type { RoutingDiagnosis } from '@/types'
import {
  type AttributionSource,
  attemptErrorKind,
  diagnosisSummary,
  extractErrorMessage,
  formatRecoverRelative,
  groupAccountRows,
  isProblemRow,
  prettyRaw,
  resolveAttribution
} from '../errorDiagnosis'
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
    expect(resolveAttribution(source({ status_code: 500 })).rule).toBe('http_500')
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
