import { describe, expect, it } from 'vitest'

import { parseQuotaWindowView, quotaWindowViewRoute } from '../entry'
import {
  buildModelErrorParams,
  cooldownRemainingMs,
  modelErrorQuery,
  parseModelErrorPlatform,
  parseModelErrorRange,
  sortModelErrors,
  statusBadges,
  type ModelErrorItem
} from '../model-summary/modelErrorSummary'

function item(model: string, total: number, noAccount = 0): ModelErrorItem {
  return {
    model,
    total,
    account_count: 0,
    count_429: 0,
    count_5xx: 0,
    count_other: 0,
    no_account_count: noAccount,
    last_at: null,
    accounts: []
  }
}

describe('quota window view routing', () => {
  it('parses ?view= with accounts as the default', () => {
    expect(parseQuotaWindowView('models')).toBe('models')
    expect(parseQuotaWindowView(['models'])).toBe('models')
    expect(parseQuotaWindowView(undefined)).toBe('accounts')
    expect(parseQuotaWindowView('bogus')).toBe('accounts')
  })

  it('builds view routes that drop the other view params', () => {
    expect(quotaWindowViewRoute('models')).toEqual({ name: 'AdminQuotaWindows', query: { view: 'models' } })
    expect(quotaWindowViewRoute('models', { range: '7d' })).toEqual({
      name: 'AdminQuotaWindows',
      query: { view: 'models', range: '7d' }
    })
    expect(quotaWindowViewRoute('accounts')).toEqual({ name: 'AdminQuotaWindows', query: {} })
  })
})

describe('model error summary helpers', () => {
  it('normalizes range and platform from the URL', () => {
    expect(parseModelErrorRange('7d')).toBe('7d')
    expect(parseModelErrorRange('30d')).toBe('24h')
    expect(parseModelErrorRange(undefined)).toBe('24h')
    expect(parseModelErrorPlatform([' openai '])).toBe('openai')
    expect(parseModelErrorPlatform(null)).toBe('')
  })

  it('computes since/until from one instant and omits empty platform', () => {
    const now = Date.UTC(2026, 11, 12, 12, 0, 0)
    expect(buildModelErrorParams('6h', '', now)).toEqual({
      since: '2026-12-12T06:00:00.000Z',
      until: '2026-12-12T12:00:00.000Z'
    })
    expect(buildModelErrorParams('7d', 'grok', now)).toEqual({
      since: '2026-12-05T12:00:00.000Z',
      until: '2026-12-12T12:00:00.000Z',
      platform: 'grok'
    })
  })

  it('keeps default values out of the query', () => {
    expect(modelErrorQuery('24h', '')).toEqual({})
    expect(modelErrorQuery('1h', 'openai')).toEqual({ range: '1h', platform: 'openai' })
  })

  it('sorts by total desc, then no-account desc, then model name', () => {
    const sorted = sortModelErrors([item('b', 1), item('a', 5), item('z', 0, 3), item('c', 1)])
    expect(sorted.map((row) => row.model)).toEqual(['a', 'b', 'c', 'z'])
  })

  it('turns status counts into toned badges ordered by count', () => {
    expect(statusBadges({ '502': 2, '429': 9, '400': 2, '529': 1 })).toEqual([
      { code: '429', count: 9, tone: 'rate_limit' },
      { code: '400', count: 2, tone: 'other' },
      { code: '502', count: 2, tone: 'server' },
      { code: '529', count: 1, tone: 'server' }
    ])
    expect(statusBadges(undefined)).toEqual([])
  })

  it('reports remaining cooldown only while it is active', () => {
    const now = Date.UTC(2026, 11, 12, 12, 0, 0)
    const until = new Date(now + 65_000).toISOString()
    expect(cooldownRemainingMs({ cooling_down: true, cooldown_until: until }, now)).toBe(65_000)
    expect(cooldownRemainingMs({ cooling_down: true, cooldown_until: until }, now + 70_000)).toBe(0)
    expect(cooldownRemainingMs({ cooling_down: false, cooldown_until: until }, now)).toBe(0)
    expect(cooldownRemainingMs({ cooling_down: true, cooldown_until: 'garbage' }, now)).toBe(0)
  })
})
