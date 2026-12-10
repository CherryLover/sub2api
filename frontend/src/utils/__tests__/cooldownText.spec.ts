import { describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'

import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import { cooldownSummary, cooldownWaitLabel, throttleReasonLabel } from '../cooldownText'

const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh, en } })
const t = (key: string, params?: Record<string, unknown>) => i18n.global.t(key, params ?? {})

const at = (sec: number) => new Date(Date.UTC(2026, 11, 10, 3, 15, sec)).toISOString()

/* 新语义样例：502 过载只记录上游建议；429 按上游冷却 */
const OVERLOAD_502 = {
  status_code: 502,
  reason: 'upstream_502_overloaded',
  retry_after_seconds: 305,
  retry_after_source: 'header:retry-after',
  retry_after_applied: false,
  cooldown_seconds: 5
}
const RATE_LIMIT_429 = {
  status_code: 429,
  reason: 'upstream_429',
  retry_after_seconds: 30,
  retry_after_source: 'header:retry-after',
  retry_after_applied: true,
  cooldown_seconds: 30
}

describe('cooldownText', () => {
  it('reads 502 overload as suggestion-not-applied + actual cooldown', () => {
    expect(cooldownSummary(t, OVERLOAD_502)).toBe('上游 502 过载 · 上游建议 305s（未采用） · 实际冷却 5s')
  })

  it('reads 429 as cooling per upstream', () => {
    expect(cooldownSummary(t, RATE_LIMIT_429)).toBe('上游 429 限流 · 按上游 30s 冷却')
  })

  it('labels the upstream error by status kind', () => {
    expect(throttleReasonLabel(t, { reason: 'upstream_529_overloaded' })).toBe('上游 529 过载')
    expect(throttleReasonLabel(t, { status_code: 500 })).toBe('上游 500')
    // 普通 503（未标 overloaded）不叫过载，但同样只记录上游建议
    expect(
      cooldownSummary(t, {
        status_code: 503,
        retry_after_seconds: 120,
        retry_after_source: 'header:retry-after',
        retry_after_applied: false,
        cooldown_seconds: 5
      })
    ).toBe('上游 503 · 上游建议 120s（未采用） · 实际冷却 5s')
    expect(throttleReasonLabel(t, { reason: 'manual' })).toBe('manual')
    expect(throttleReasonLabel(t, null)).toBe('')
  })

  it('falls back for legacy and default records', () => {
    // 旧记录无 applied 标记：有上游秒数即按上游冷却
    expect(cooldownWaitLabel(t, { retry_after_seconds: 60, retry_after_source: 'header:retry-after' })).toBe(
      '按上游 60s 冷却'
    )
    expect(cooldownWaitLabel(t, { retry_after_source: 'default', rate_limited_at: at(0), rate_limit_reset_at: at(5) })).toBe(
      '默认冷却 5s'
    )
    expect(cooldownWaitLabel(t, { retry_after_source: 'default' })).toBe('默认冷却')
    expect(cooldownWaitLabel(t, { rate_limited_at: at(0), rate_limit_reset_at: at(20) })).toBe('冷却 20s')
    expect(cooldownWaitLabel(t, {})).toBe('')
  })

  it('shows the actual cooldown when an applied suggestion was capped', () => {
    expect(cooldownWaitLabel(t, { retry_after_seconds: 600, retry_after_applied: true, cooldown_seconds: 300 })).toBe(
      '上游建议 600s · 实际冷却 300s'
    )
  })

  it('has the same wording in English', () => {
    i18n.global.locale.value = 'en'
    try {
      expect(cooldownSummary(t, OVERLOAD_502)).toBe(
        'Upstream 502 overloaded · upstream suggested 305s (not applied) · actual cooldown 5s'
      )
      expect(cooldownSummary(t, RATE_LIMIT_429)).toBe('Upstream 429 rate limited · cooling 30s as upstream asked')
    } finally {
      i18n.global.locale.value = 'zh'
    }
  })
})
