import { describe, expect, it } from 'vitest'

import type { QuotaWindowHistoryRecord } from '@/types'
import {
  buildAccountOptions,
  buildModelRows,
  buildTrendPoints,
  buildUsageQuery,
  estimateFullEquivalent,
  formatUtilization,
  isQuotaWindowHistorySupported,
  lacksFiveHourWindow,
  median,
  normalizeQuotaWindowType,
  parseQuotaWindowAccountId,
  preferQuotaWindow,
  quotaWindowRoute,
  redirectLegacyQuotaWindowRoute,
  resolveFullEquivalentTokens,
  summarizeFullEquivalentDrift,
  type QuotaWindowTrendPoint
} from '../quotaWindowHistory'

function makeRecord(overrides: Partial<QuotaWindowHistoryRecord> = {}): QuotaWindowHistoryRecord {
  return {
    id: 1,
    account_id: 7,
    platform: 'openai',
    window_type: '5h',
    window_start: '2026-12-09T00:00:00Z',
    window_end: '2026-12-09T05:00:00Z',
    peak_utilization: 80,
    last_utilization: 80,
    pause_triggered: false,
    total_requests: 40,
    total_tokens: 80000,
    input_tokens: 50000,
    output_tokens: 20000,
    cache_read_tokens: 8000,
    cache_creation_tokens: 2000,
    total_cost: 4,
    total_user_cost: 4.8,
    model_breakdown: [],
    status: 'settled',
    created_at: '2026-12-09T00:10:00Z',
    updated_at: '2026-12-09T05:02:10Z',
    estimated_full_requests: 50,
    estimated_full_tokens: 100000,
    estimated_full_cost: 5,
    ...overrides
  }
}

function point(fullTokens: number | null, isActive = false): QuotaWindowTrendPoint {
  return { windowEnd: '', requests: 0, tokens: 0, fullTokens, peakUtilization: 50, isActive }
}

describe('isQuotaWindowHistorySupported', () => {
  it.each([
    ['openai', 'oauth', true],
    ['anthropic', 'oauth', true],
    ['anthropic', 'setup-token', true],
    ['openai', 'apikey', false],
    ['anthropic', 'apikey', false],
    ['gemini', 'oauth', false],
    ['antigravity', 'oauth', false]
  ] as const)('%s/%s → %s', (platform, type, expected) => {
    expect(isQuotaWindowHistorySupported({ platform, type })).toBe(expected)
  })

  it('treats missing account as unsupported', () => {
    expect(isQuotaWindowHistorySupported(null)).toBe(false)
  })
})

describe('window type & route', () => {
  it('falls back to 5h for unknown input', () => {
    expect(normalizeQuotaWindowType('7d')).toBe('7d')
    expect(normalizeQuotaWindowType('30d')).toBe('5h')
    expect(normalizeQuotaWindowType(undefined)).toBe('5h')
  })

  it('builds the standalone route with account + window query', () => {
    expect(quotaWindowRoute(7, '7d')).toEqual({
      name: 'AdminQuotaWindows',
      query: { account: '7', window: '7d' }
    })
    expect(quotaWindowRoute(7)).toEqual({ name: 'AdminQuotaWindows', query: { account: '7', window: '5h' } })
  })

  it('parses ?account= as a positive integer, otherwise 0', () => {
    expect(parseQuotaWindowAccountId('12')).toBe(12)
    expect(parseQuotaWindowAccountId(['3', '4'])).toBe(3)
    for (const raw of [undefined, null, '', '0', '-1', '1.5', 'abc']) {
      expect(parseQuotaWindowAccountId(raw), String(raw)).toBe(0)
    }
  })

  it('redirects the legacy per-account route and keeps its query', () => {
    expect(redirectLegacyQuotaWindowRoute({ params: { id: '7' }, query: { window: '7d' } })).toEqual({
      name: 'AdminQuotaWindows',
      query: { window: '7d', account: '7' }
    })
  })
})

describe('window availability', () => {
  it('flags accounts whose sample has 7d but no 5h', () => {
    expect(lacksFiveHourWindow([{ window_type: '7d' }, { window_type: '7d' }])).toBe(true)
    expect(lacksFiveHourWindow([{ window_type: '7d' }, { window_type: '5h' }])).toBe(false)
    expect(lacksFiveHourWindow([{ window_type: '5h' }])).toBe(false)
    // 尚无任何记录时不下结论
    expect(lacksFiveHourWindow([])).toBe(false)
  })

  it('forces 7d only when 5h is missing', () => {
    expect(preferQuotaWindow('5h', true)).toBe('7d')
    expect(preferQuotaWindow('7d', true)).toBe('7d')
    expect(preferQuotaWindow('5h', false)).toBe('5h')
    expect(preferQuotaWindow('7d', false)).toBe('7d')
  })
})

describe('full-quota equivalent', () => {
  it('scales linearly by peak utilization', () => {
    expect(estimateFullEquivalent(80000, 80)).toBe(100000)
    expect(estimateFullEquivalent(1000, 5)).toBe(20000)
  })

  it('refuses to estimate below 5% peak', () => {
    expect(estimateFullEquivalent(1000, 4.9)).toBeNull()
    expect(estimateFullEquivalent(1000, 0)).toBeNull()
    expect(estimateFullEquivalent(1000, Number.NaN)).toBeNull()
  })

  it('prefers backend estimate, keeps backend null, computes when field is absent', () => {
    expect(resolveFullEquivalentTokens(makeRecord({ estimated_full_tokens: 123 }))).toBe(123)
    expect(resolveFullEquivalentTokens(makeRecord({ estimated_full_tokens: null }))).toBeNull()
    const legacy = makeRecord({ total_tokens: 5000, peak_utilization: 50 }) as Partial<QuotaWindowHistoryRecord>
    delete legacy.estimated_full_tokens
    expect(resolveFullEquivalentTokens(legacy as QuotaWindowHistoryRecord)).toBe(10000)
  })
})

describe('trend & drift', () => {
  it('sorts points chronologically and flags the live period', () => {
    const points = buildTrendPoints([
      makeRecord({ window_end: '2026-12-09T10:00:00Z', status: 'active', estimated_full_tokens: null }),
      makeRecord({ window_end: '2026-12-09T05:00:00Z' })
    ])
    expect(points.map((p) => p.windowEnd)).toEqual(['2026-12-09T05:00:00Z', '2026-12-09T10:00:00Z'])
    expect(points.map((p) => p.isActive)).toEqual([false, true])
    expect(points[0].fullTokens).toBe(100000)
  })

  it('computes median for odd and even sizes', () => {
    expect(median([])).toBeNull()
    expect(median([3, 1, 2])).toBe(2)
    expect(median([4, 1, 3, 2])).toBe(2.5)
  })

  it('flags shrink when latest settled drops 15%+ below history median', () => {
    const drift = summarizeFullEquivalentDrift([point(100), point(110), point(90), point(80), point(999, true)])
    expect(drift).toMatchObject({ latest: 80, baseline: 100, sampleSize: 3, isShrinking: true })
    expect(drift?.deltaRatio).toBeCloseTo(-0.2)
  })

  it('stays calm within normal range and skips non-estimated periods', () => {
    const drift = summarizeFullEquivalentDrift([point(100), point(null), point(95)])
    expect(drift).toMatchObject({ latest: 95, baseline: 100, isShrinking: false, sampleSize: 1 })
  })

  it('needs two settled estimates', () => {
    expect(summarizeFullEquivalentDrift([point(100), point(80, true)])).toBeNull()
  })
})

describe('buildModelRows', () => {
  it('sorts by tokens and computes request share', () => {
    const base = { input_tokens: 0, output_tokens: 0, cache_read_tokens: 0, cache_creation_tokens: 0, cost: 0, user_cost: 0 }
    const rows = buildModelRows([
      { ...base, model: 'small', requests: 30, total_tokens: 100 },
      { ...base, model: 'big', upstream_model: 'big-up', requests: 10, total_tokens: 900 }
    ])
    expect(rows.map((r) => r.model)).toEqual(['big', 'small'])
    expect(rows.map((r) => r.requestShare)).toEqual([0.25, 0.75])
    expect(rows[0].key).toBe('big::big-up')
  })

  it('handles zero requests without NaN', () => {
    const rows = buildModelRows([
      { model: 'm', requests: 0, total_tokens: 0, input_tokens: 0, output_tokens: 0, cache_read_tokens: 0, cache_creation_tokens: 0, cost: 0, user_cost: 0 }
    ])
    expect(rows[0].requestShare).toBe(0)
  })
})

describe('buildUsageQuery', () => {
  it('covers the window in local dates and does not spill past midnight end', () => {
    const start = new Date(2026, 11, 8, 19, 0).toISOString()
    const end = new Date(2026, 11, 9, 0, 0).toISOString()
    const query = buildUsageQuery(7, { window_start: start, window_end: end }, new Date(2027, 0, 1).getTime())
    expect(query).toEqual({ account_id: '7', start_date: '2026-12-08', end_date: '2026-12-08' })
  })

  it('clamps a live window to now', () => {
    const start = new Date(2026, 11, 3, 12, 0).toISOString()
    const end = new Date(2026, 11, 10, 12, 0).toISOString()
    const query = buildUsageQuery(7, { window_start: start, window_end: end }, new Date(2026, 11, 5, 9, 0).getTime())
    expect(query.end_date).toBe('2026-12-05')
  })
})

describe('display helpers', () => {
  it('formats utilization with one decimal', () => {
    expect(formatUtilization(80)).toBe('80%')
    expect(formatUtilization(33.333)).toBe('33.3%')
    expect(formatUtilization(null)).toBe('-')
  })

  it('lists supported accounts by name and keeps current account selectable', () => {
    const options = buildAccountOptions(
      [
        { id: 2, name: 'b', platform: 'anthropic', type: 'setup-token' },
        { id: 1, name: 'a', platform: 'openai', type: 'oauth' },
        { id: 3, name: 'c', platform: 'gemini', type: 'oauth' }
      ],
      { id: 9, name: 'z-key', platform: 'openai', type: 'apikey' }
    )
    expect(options.map((o) => o.id)).toEqual([1, 2, 9])
  })
})
