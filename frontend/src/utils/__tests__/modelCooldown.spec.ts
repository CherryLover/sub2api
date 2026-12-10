import { describe, expect, it } from 'vitest'

import type { Account } from '@/types'
import {
  cooldownFingerprint,
  cooldownStatusCode,
  cooldownWait,
  formatRemaining,
  hasActiveModelCooldown,
  listActiveCooldowns,
  readLastCooldownEvent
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

  it('describes the upstream wait: parsed, default, legacy', () => {
    expect(cooldownWait({ retry_after_seconds: 305, retry_after_source: 'header:retry-after' })).toEqual({
      seconds: 305,
      source: 'header:retry-after',
      isDefault: false
    })
    expect(
      cooldownWait({ retry_after_source: 'default', rate_limited_at: at(0), rate_limit_reset_at: at(5) })
    ).toEqual({ seconds: 5, source: null, isDefault: true })
    expect(cooldownWait({ rate_limited_at: at(0), rate_limit_reset_at: at(60) })).toEqual({
      seconds: 60,
      source: null,
      isDefault: false
    })
    expect(cooldownWait({})).toEqual({ seconds: null, source: null, isDefault: false })
  })

  it('formats remaining time with second precision', () => {
    expect(formatRemaining(-1)).toBe('0s')
    expect(formatRemaining(4_200)).toBe('5s')
    expect(formatRemaining(65_000)).toBe('1m 05s')
    expect(formatRemaining(2 * 3600_000 + 3 * 60_000)).toBe('2h 03m')
    expect(formatRemaining(26 * 3600_000)).toBe('1d 2h')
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
  })
})
