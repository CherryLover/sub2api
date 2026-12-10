import { describe, expect, it } from 'vitest'

import { gatewayWaiting, groupAccountRows } from '../errorDiagnosis'
import {
  accountCooldown,
  accountVerdicts,
  attemptCooldownRecord,
  formatPct,
  headersText,
  waitSourceLabel
} from '../errorDiagnosisChecks'
import { groupAccountsDiagnosisFixture } from '@/components/admin/usage/__tests__/routingFixtures'
import { mscDiagnosisFixture } from '@/components/admin/errorDiagnosis/__tests__/mscFixtures'

const t = (key: string, params?: Record<string, unknown>) => `${key.split('.').slice(-2).join('.')}${params ? JSON.stringify(params) : ''}`
const NOW = Date.parse('2026-12-09T09:35:00Z')

describe('accountVerdicts', () => {
  it('maps backend checks one to one', () => {
    const g2 = groupAccountRows(mscDiagnosisFixture).find((r) => r.id === 29)!
    expect(accountVerdicts(g2, NOW)).toEqual({
      statusOk: true, quotaLimited: true, quotaOk: true, modelSupported: true, cooling: true, hasSlot: false
    })
  })

  it('infers legacy group accounts from stage, reason and load', () => {
    const rows = groupAccountRows(groupAccountsDiagnosisFixture)
    const byId = (id: number) => accountVerdicts(rows.find((r) => r.id === id)!, NOW)
    // 尝试过：关卡全过；额度是否配置无从得知
    expect(byId(21)).toEqual({ statusOk: true, quotaLimited: null, quotaOk: true, modelSupported: true, cooling: false, hasSlot: true })
    expect(byId(23)).toMatchObject({ quotaLimited: true, quotaOk: false, statusOk: null, hasSlot: true })
    expect(byId(24)).toMatchObject({ hasSlot: false })
    expect(byId(25)).toMatchObject({ statusOk: false, modelSupported: null, hasSlot: null })
    expect(byId(29)).toMatchObject({ cooling: true })
  })

  it('uses legacy candidate gate results', () => {
    const [row] = groupAccountRows({
      pool_size: 1,
      candidates: [{
        account_id: 1, account_name: 'c', reason: 'model_not_supported', load_current: 0, load_max: 0,
        checks: { platform: true, schedulable: true, quota: true, model: false }
      }]
    })
    expect(accountVerdicts(row, NOW)).toEqual({
      statusOk: true, quotaLimited: null, quotaOk: true, modelSupported: false, cooling: null, hasSlot: null
    })
  })
})

describe('accountCooldown', () => {
  it('prefers the account snapshot and takes the wait source from its last attempt', () => {
    const rows = groupAccountRows(mscDiagnosisFixture)
    const attempts = mscDiagnosisFixture.attempts!
    expect(accountCooldown(rows.find((r) => r.id === 29)!, attempts)).toEqual({
      until: '2026-12-10T03:19:22Z',
      record: {
        status_code: 502,
        reason: 'upstream_502_overloaded',
        retry_after_seconds: 245,
        retry_after_source: 'header:retry-after',
        retry_after_applied: undefined,
        cooldown_seconds: undefined,
        rate_limit_reset_at: '2026-12-10T03:19:22Z'
      }
    })
    expect(accountCooldown(rows.find((r) => r.id === 31)!, attempts)).toEqual({ until: null, record: {} })
  })

  it('falls back to the attempt cooldown when the snapshot has none', () => {
    const [row] = groupAccountRows({ pool_size: 1, candidates: null, group_accounts: [{ account_id: 7, stage: 'tried' }] })
    const attempts = [{ attempt: 1, account_id: 7, account_name: 'x', status_code: 429, duration_ms: 1, cooldown_until: '2026-12-09T09:40:00Z' }]
    expect(accountCooldown(row, attempts).until).toBe('2026-12-09T09:40:00Z')
  })

  it('carries upstream suggestion vs applied cooldown from the attempt', () => {
    expect(
      attemptCooldownRecord({
        attempt: 1, account_id: 7, account_name: 'x', status_code: 502, duration_ms: 1,
        retry_after_seconds: 305, retry_after_source: 'header:retry-after', retry_after_applied: false, cooldown_seconds: 5
      })
    ).toMatchObject({ status_code: 502, retry_after_seconds: 305, retry_after_applied: false, cooldown_seconds: 5 })
    expect(attemptCooldownRecord(undefined)).toEqual({})
  })
})

describe('gatewayWaiting', () => {
  it('prefers summary.waiting, sums rows otherwise, null for legacy data', () => {
    expect(gatewayWaiting(mscDiagnosisFixture, [])).toBe(3)
    const noSummary = { ...mscDiagnosisFixture, summary: null }
    expect(gatewayWaiting(noSummary, groupAccountRows(noSummary))).toBe(3)
    expect(gatewayWaiting(groupAccountsDiagnosisFixture, groupAccountRows(groupAccountsDiagnosisFixture))).toBeNull()
  })
})

describe('labels and formatting', () => {
  it('labels wait sources', () => {
    expect(waitSourceLabel(t, 'header:retry-after-ms')).toBe('waitSource.header{"name":"retry-after-ms"}')
    expect(waitSourceLabel(t, 'body:headers.retry-after')).toBe('waitSource.body{"name":"headers.retry-after"}')
    // 默认冷却由等待文案（cooldownText）表达，来源列不重复
    expect(waitSourceLabel(t, 'default')).toBe('')
    expect(waitSourceLabel(t, '')).toBe('')
  })

  it('formats percentages', () => {
    expect(formatPct(42.4)).toBe('42%')
    expect(formatPct(null)).toBe('')
  })

  it('serialises headers sorted by key', () => {
    expect(headersText({ b: '2', a: '1' })).toBe('a: 1\nb: 2')
    expect(headersText(null)).toBe('')
  })
})
