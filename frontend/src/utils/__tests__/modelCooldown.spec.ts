import { describe, expect, it } from 'vitest'

import type { Account } from '@/types'
import {
  cooldownFingerprint,
  cooldownDecision,
  cooldownStatusCode,
  hasActiveModelCooldown,
  listActiveCooldowns,
  listActiveThrottleEvents,
  listThrottleEvents,
  readLastCooldownEvent,
  throttleKind
} from '../modelCooldown'

const NOW = Date.UTC(2026, 11, 10, 3, 15, 0)
const at = (offsetSec: number) => new Date(NOW + offsetSec * 1000).toISOString()
const acc = (extra: Record<string, unknown>) => ({ extra }) as Pick<Account, 'extra'>

describe('modelCooldown', () => {
  it('lists only future entries, soonest first', () => {
    const account = acc({
      model_rate_limits: {
        'gpt-5': { rate_limit_reset_at: at(300) },
        'gpt-4o': { rate_limit_reset_at: at(5) },
        old: { rate_limit_reset_at: at(-1) },
        broken: { rate_limit_reset_at: 'nope' }
      }
    })
    expect(listActiveCooldowns(account, NOW).map((e) => e.model)).toEqual(['gpt-4o', 'gpt-5'])
    expect(hasActiveModelCooldown(account, NOW)).toBe(true)
    expect(hasActiveModelCooldown(account, NOW + 301_000)).toBe(false)
  })

  it('tolerates missing / malformed extra', () => {
    expect(listActiveCooldowns(null, NOW)).toEqual([])
    expect(listActiveCooldowns(acc({ model_rate_limits: [] }), NOW)).toEqual([])
    expect(readLastCooldownEvent(acc({ last_cooldown_event: 'x' }))).toBeNull()
    expect(readLastCooldownEvent(acc({ last_cooldown_event: { model: 'gpt-5' } }))?.model).toBe('gpt-5')
  })

  it('derives the status code from status_code or legacy reason', () => {
    expect(cooldownStatusCode({ status_code: 502 })).toBe(502)
    expect(cooldownStatusCode({ reason: 'upstream_529_overloaded' })).toBe(529)
    expect(cooldownStatusCode({ reason: 'manual' })).toBeNull()
    expect(cooldownStatusCode(null)).toBeNull()
  })

  it('classifies 429 as rate limit, 529 / *_overloaded as overload, plain 5xx as other', () => {
    expect(throttleKind({ status_code: 429 })).toBe('rate_limit')
    expect(throttleKind({ reason: 'upstream_502_overloaded' })).toBe('overload')
    expect(throttleKind({ status_code: 529 })).toBe('overload')
    expect(throttleKind({ status_code: 503, reason: 'upstream_503_overloaded' })).toBe('overload')
    expect(throttleKind({ status_code: 503 })).toBe('other')
    expect(throttleKind({ status_code: 502, reason: 'upstream_502' })).toBe('other')
    expect(throttleKind({ status_code: 500 })).toBe('other')
    expect(throttleKind({})).toBe('other')
  })

  it('splits upstream suggestion from the applied cooldown', () => {
    // 新语义 · 502 过载：上游建议只记录，实际默认 5s
    expect(
      cooldownDecision({
        retry_after_seconds: 305,
        retry_after_source: 'header:retry-after',
        retry_after_applied: false,
        cooldown_seconds: 5
      })
    ).toEqual({ suggestedSeconds: 305, source: 'header:retry-after', isDefault: false, applied: false, effectiveSeconds: 5 })
    // 新语义 · 429：按上游冷却
    expect(
      cooldownDecision({ retry_after_seconds: 30, retry_after_source: 'body:x', retry_after_applied: true, cooldown_seconds: 30 })
    ).toMatchObject({ suggestedSeconds: 30, applied: true, effectiveSeconds: 30 })
    // 旧记录无 applied：有上游秒数即视为已采用；实际冷却以 reset − limited 推算
    expect(
      cooldownDecision({ retry_after_seconds: 60, retry_after_source: 'header:retry-after', rate_limited_at: at(0), rate_limit_reset_at: at(60) })
    ).toMatchObject({ suggestedSeconds: 60, applied: true, effectiveSeconds: 60 })
    // 默认冷却：上游没给
    expect(
      cooldownDecision({ retry_after_source: 'default', rate_limited_at: at(0), rate_limit_reset_at: at(5) })
    ).toEqual({ suggestedSeconds: null, source: null, isDefault: true, applied: false, effectiveSeconds: 5 })
    expect(cooldownDecision({})).toEqual({
      suggestedSeconds: null,
      source: null,
      isDefault: false,
      applied: false,
      effectiveSeconds: null
    })
  })

  it('lists recent throttles per model, newest first, kept after expiry', () => {
    const account = acc({
      model_throttle_last: {
        'gpt-5': { status_code: 502, rate_limited_at: at(-120), rate_limit_reset_at: at(-115) },
        'gpt-4o': { status_code: 429, rate_limited_at: at(-2), rate_limit_reset_at: at(28) },
        ancient: { status_code: 429, rate_limited_at: at(-25 * 3600), rate_limit_reset_at: at(-25 * 3600 + 5) }
      },
      // 同模型更新的冷却覆盖 throttle_last；只在冷却表里出现的模型也要列出
      model_rate_limits: {
        'gpt-5': { status_code: 502, rate_limited_at: at(-1), rate_limit_reset_at: at(4) },
        'legacy-only': { rate_limit_reset_at: at(60) }
      },
      last_cooldown_event: { model: 'gpt-4o', status_code: 429, rate_limited_at: at(-300), rate_limit_reset_at: at(-270) }
    })
    const events = listThrottleEvents(account, NOW)
    expect(events.map((e) => [e.model, e.active])).toEqual([
      ['gpt-5', true],
      ['gpt-4o', true],
      ['legacy-only', true]
    ])
    expect(events[1].record.rate_limited_at).toBe(at(-2))
    expect(listThrottleEvents(account, NOW + 3600_000).map((e) => [e.model, e.active])).toEqual([
      ['gpt-5', false],
      ['gpt-4o', false]
    ])
    expect(listThrottleEvents(null, NOW)).toEqual([])
  })

  it('prefers an active cooldown over an expired record for the same model', () => {
    const account = acc({
      model_throttle_last: {
        'gpt-5': { status_code: 502, rate_limited_at: at(-600), rate_limit_reset_at: at(-595) },
        'gpt-4o': { status_code: 429, rate_limited_at: at(-5), rate_limit_reset_at: at(25) }
      },
      model_rate_limits: {
        // 旧冷却表无发生时间，但仍在冷却：必须胜过已过期的 throttle_last
        'gpt-5': { reason: 'upstream_429', rate_limit_reset_at: at(60) },
        // 更晚但已过期：不能盖掉冷却中的记录
        'gpt-4o': { status_code: 429, rate_limited_at: at(-1), rate_limit_reset_at: at(-0.5) }
      }
    })
    const byModel = Object.fromEntries(listThrottleEvents(account, NOW).map((e) => [e.model, e]))
    expect(byModel['gpt-5'].active).toBe(true)
    expect(byModel['gpt-5'].record.reason).toBe('upstream_429')
    expect(byModel['gpt-4o'].active).toBe(true)
    expect(byModel['gpt-4o'].record.rate_limited_at).toBe(at(-5))
  })

  it('lists only still-cooling throttles for the account list', () => {
    const account = acc({
      model_throttle_last: {
        recovered: { status_code: 502, rate_limited_at: at(-120), rate_limit_reset_at: at(-115) },
        cooling: { status_code: 429, rate_limited_at: at(-2), rate_limit_reset_at: at(28) }
      }
    })
    expect(listActiveThrottleEvents(account, NOW).map((e) => e.model)).toEqual(['cooling'])
    expect(listActiveThrottleEvents(account, NOW + 28_000)).toEqual([])
    expect(listActiveThrottleEvents(null, NOW)).toEqual([])
  })

  it('fingerprint changes when cooldown state changes', () => {
    const a = acc({ model_rate_limits: { 'gpt-5': { rate_limit_reset_at: at(5) } } })
    const b = acc({ model_rate_limits: { 'gpt-5': { rate_limit_reset_at: at(10) } } })
    const c = acc({
      model_rate_limits: { 'gpt-5': { rate_limit_reset_at: at(5) } },
      last_cooldown_event: { model: 'gpt-5', rate_limited_at: at(0) }
    })
    expect(cooldownFingerprint(a)).toBe(cooldownFingerprint(acc({ model_rate_limits: { 'gpt-5': { rate_limit_reset_at: at(5) } } })))
    expect(cooldownFingerprint(a)).not.toBe(cooldownFingerprint(b))
    expect(cooldownFingerprint(a)).not.toBe(cooldownFingerprint(c))
    const d = acc({
      model_rate_limits: { 'gpt-5': { rate_limit_reset_at: at(5) } },
      model_throttle_last: { 'gpt-4o': { rate_limited_at: at(-10) } }
    })
    expect(cooldownFingerprint(a)).not.toBe(cooldownFingerprint(d))
  })
})
