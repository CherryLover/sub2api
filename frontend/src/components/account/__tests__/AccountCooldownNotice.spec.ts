import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'

import zh from '@/i18n/locales/zh'
import AccountCooldownNotice from '../AccountCooldownNotice.vue'
import { NOW_TICK_INTERVAL_MS, _resetNowTick } from '@/composables/useNowTick'
import type { Account } from '@/types'

const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })

const T0 = Date.UTC(2026, 11, 10, 3, 15, 0)
const at = (offsetSec: number) => new Date(T0 + offsetSec * 1000).toISOString()

const mountNotice = (extra: Record<string, unknown>) =>
  mount(AccountCooldownNotice, {
    props: { account: { id: 1, extra } as unknown as Account },
    global: { plugins: [i18n] }
  })

const rowTexts = (wrapper: ReturnType<typeof mountNotice>) =>
  wrapper.findAll('[data-test="throttle-row"]').map((row) => ({
    kind: row.attributes('data-kind'),
    active: row.attributes('data-active'),
    status: row.get('[data-test="throttle-status"]').text(),
    state: row.get('[data-test="throttle-state"]').text(),
    detail: row.get('[data-test="throttle-detail"]').text()
  }))

/** 502 过载：上游建议 305s 只记录，实际冷却 5s */
const overload = (offset: number) => ({
  status_code: 502,
  reason: 'upstream_502_overloaded',
  retry_after_seconds: 305,
  retry_after_source: 'header:retry-after',
  retry_after_applied: false,
  cooldown_seconds: 5,
  rate_limited_at: at(offset),
  rate_limit_reset_at: at(offset + 5)
})

/** 429：按上游 30s 冷却 */
const rateLimit = (offset: number) => ({
  status_code: 429,
  reason: 'upstream_429',
  retry_after_seconds: 30,
  retry_after_source: 'header:retry-after',
  retry_after_applied: true,
  cooldown_seconds: 30,
  rate_limited_at: at(offset),
  rate_limit_reset_at: at(offset + 30),
  message: 'slow down'
})

describe('AccountCooldownNotice', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(T0)
    _resetNowTick()
  })

  afterEach(() => {
    _resetNowTick()
    vi.useRealTimers()
  })

  it('renders nothing without any throttle data', () => {
    expect(mountNotice({}).find('[data-test="cooldown-notice"]').exists()).toBe(false)
  })

  it('lists per-model 502 / 429 newest first with suggestion vs applied cooldown', () => {
    const wrapper = mountNotice({
      model_throttle_last: {
        'gpt-5': overload(-2),
        'gpt-4o': rateLimit(-10),
        'o3': overload(-125)
      },
      model_rate_limits: { 'gpt-5': overload(-2), 'gpt-4o': rateLimit(-10) }
    })

    expect(wrapper.get('[data-test="cooldown-notice"]').attributes('data-state')).toBe('active')
    expect(rowTexts(wrapper)).toEqual([
      {
        kind: 'overload',
        active: 'true',
        status: '502',
        state: '剩 3s',
        detail: '2s前 · 上游建议 305s（未采用） · 实际冷却 5s'
      },
      { kind: 'rate_limit', active: 'true', status: '429', state: '剩 20s', detail: '10s前 · 按上游 30s 冷却' },
      {
        kind: 'overload',
        active: 'false',
        status: '502',
        state: '已恢复',
        detail: '2m 05s前 · 上游建议 305s（未采用） · 实际冷却 5s'
      }
    ])
    expect(wrapper.findAll('[data-test="throttle-row"]')[1].attributes('title')).toContain('上游 429 限流 · 按上游 30s 冷却')
    expect(wrapper.find('[data-test="throttle-more"]').exists()).toBe(false)
  })

  it('keeps expired throttles as 已恢复 and folds rows beyond 3 into +N', async () => {
    const wrapper = mountNotice({
      model_throttle_last: {
        a: overload(-1),
        b: rateLimit(-20),
        c: overload(-60),
        d: rateLimit(-600),
        e: overload(-3600)
      }
    })
    expect(wrapper.findAll('[data-test="throttle-row"]')).toHaveLength(3)
    expect(wrapper.get('[data-test="throttle-more"]').text()).toBe('+2 个模型')

    vi.advanceTimersByTime(NOW_TICK_INTERVAL_MS * 60)
    await nextTick()

    expect(wrapper.get('[data-test="cooldown-notice"]').attributes('data-state')).toBe('recovered')
    expect(rowTexts(wrapper).map((r) => r.state)).toEqual(['已恢复', '已恢复', '已恢复'])
  })

  it('drops throttles older than 24h unless still cooling', () => {
    const wrapper = mountNotice({ model_throttle_last: { old: rateLimit(-25 * 3600) } })
    expect(wrapper.find('[data-test="cooldown-notice"]').exists()).toBe(false)
  })

  it('falls back to legacy cooldown data (no model_throttle_last, no applied flag)', () => {
    const wrapper = mountNotice({
      last_cooldown_event: {
        model: 'gpt-5',
        reason: 'upstream_429',
        retry_after_seconds: 60,
        retry_after_source: 'header:retry-after',
        rate_limited_at: at(-1),
        rate_limit_reset_at: at(59)
      },
      model_rate_limits: {
        'claude-opus-5': { rate_limit_reset_at: at(60) },
        'gpt-5': { reason: 'upstream_429', rate_limited_at: at(-1), rate_limit_reset_at: at(59) }
      }
    })
    const rows = rowTexts(wrapper)
    expect(rows[0]).toMatchObject({ kind: 'rate_limit', status: '429', detail: '1s前 · 按上游 60s 冷却' })
    // 无时间、无状态码的旧冷却：仍列出且显示倒计时
    expect(rows[1]).toMatchObject({ kind: 'other', status: '—', state: '剩 1m 00s' })
  })
})
