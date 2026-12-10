import { describe, expect, it } from 'vitest'

import { formatRemaining, parseMs, remainingMs } from '../cooldownTime'

const NOW = Date.parse('2026-12-09T09:35:00Z')

describe('cooldownTime', () => {
  it('parses ISO time, invalid → NaN', () => {
    expect(parseMs('2026-12-09T09:35:00Z')).toBe(NOW)
    expect(Number.isNaN(parseMs('garbage'))).toBe(true)
    expect(Number.isNaN(parseMs(null))).toBe(true)
  })

  it('computes remaining ms, invalid → null', () => {
    expect(remainingMs('2026-12-09T09:35:05Z', NOW)).toBe(5000)
    expect(remainingMs('2026-12-09T09:34:55Z', NOW)).toBe(-5000)
    expect(remainingMs('garbage', NOW)).toBeNull()
    expect(remainingMs(undefined, NOW)).toBeNull()
  })

  it('formats second-precision countdowns', () => {
    expect(formatRemaining(-1)).toBe('0s')
    expect(formatRemaining(Number.NaN)).toBe('0s')
    expect(formatRemaining(4_200)).toBe('5s')
    expect(formatRemaining(4_999)).toBe('5s')
    expect(formatRemaining(65_000)).toBe('1m 05s')
    expect(formatRemaining(245_000)).toBe('4m 05s')
    expect(formatRemaining(3_725_000)).toBe('1h 02m')
    expect(formatRemaining(26 * 3600_000)).toBe('1d 2h')
  })
})
