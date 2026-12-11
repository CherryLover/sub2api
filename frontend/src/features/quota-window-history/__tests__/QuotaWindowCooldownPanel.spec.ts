import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'

import zh from '@/i18n/locales/zh'
import { NOW_TICK_INTERVAL_MS, _resetNowTick } from '@/composables/useNowTick'
import type { Account } from '@/types'
import QuotaWindowCooldownPanel from '../components/QuotaWindowCooldownPanel.vue'

const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })

const T0 = Date.UTC(2026, 11, 10, 3, 15, 0)
const at = (offsetSec: number) => new Date(T0 + offsetSec * 1000).toISOString()

const mountPanel = (extra: Record<string, unknown> | null, loadFailed = false) =>
  mount(QuotaWindowCooldownPanel, {
    props: { account: extra ? ({ id: 7, extra } as unknown as Account) : null, loadFailed },
    global: { plugins: [i18n] }
  })

type PanelWrapper = ReturnType<typeof mountPanel>

const cellTexts = (wrapper: PanelWrapper, name: string) =>
  wrapper.findAll(`[data-test="cooldown-${name}"]`).map((cell) => cell.text())

/* ---------- 典型记录：502 过载只记录上游建议 / 429 按上游 / 默认冷却 ---------- */

const overload = (offset: number) => ({
  status_code: 502,
  reason: 'upstream_502_overloaded',
  retry_after_seconds: 305,
  retry_after_source: 'header:retry-after',
  retry_after_applied: false,
  cooldown_seconds: 5,
  rate_limited_at: at(offset),
  rate_limit_reset_at: at(offset + 5),
  message: 'server overloaded'
})

const rateLimit = (offset: number) => ({
  status_code: 429,
  reason: 'upstream_429',
  retry_after_seconds: 30,
  retry_after_source: 'header:retry-after',
  retry_after_applied: true,
  cooldown_seconds: 30,
  rate_limited_at: at(offset),
  rate_limit_reset_at: at(offset + 30)
})

const defaultCooldown = (offset: number) => ({
  reason: 'upstream_502_overloaded',
  retry_after_source: 'default',
  rate_limited_at: at(offset),
  rate_limit_reset_at: at(offset + 5)
})

describe('QuotaWindowCooldownPanel', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(T0)
    _resetNowTick()
  })

  afterEach(() => {
    _resetNowTick()
    vi.useRealTimers()
  })

  it('renders a table with a header row', () => {
    const wrapper = mountPanel({ model_throttle_last: { 'gpt-5': overload(-2) } })
    expect(wrapper.find('[data-test="cooldown-table"]').exists()).toBe(true)
    expect(cellTexts(wrapper, 'th')).toEqual([
      '模型',
      '状态码',
      '上游错误',
      '上游建议等待',
      '实际冷却',
      '触发时间',
      '恢复时间',
      '状态'
    ])
  })

  it('fills every column; active rows highlighted, recovered rows kept as history', () => {
    const wrapper = mountPanel({
      model_throttle_last: {
        'gpt-5': overload(-2),
        'gpt-4o': rateLimit(-10),
        o3: overload(-125)
      },
      model_rate_limits: { 'gpt-default': defaultCooldown(-1) }
    })
    const rows = wrapper.findAll('[data-test="cooldown-row"]')
    expect(rows.map((r) => r.attributes('data-active'))).toEqual(['true', 'true', 'true', 'false'])
    expect(rows[0].classes()).toContain('bg-amber-50')
    expect(rows[3].classes()).not.toContain('bg-amber-50')

    expect(cellTexts(wrapper, 'model')).toEqual(['gpt-default', 'gpt-5', 'gpt-4o', 'o3'])
    expect(cellTexts(wrapper, 'code')).toEqual(['502', '502', '429', '502'])
    expect(cellTexts(wrapper, 'suggested')).toEqual(['上游未给出', '305s（未采用）', '30s', '305s（未采用）'])
    expect(cellTexts(wrapper, 'actual')).toEqual(['默认 5s', '5s', '30s', '5s'])
    expect(cellTexts(wrapper, 'state')).toEqual(['冷却中 · 剩 4s', '冷却中 · 剩 3s', '冷却中 · 剩 20s', '已恢复'])
    expect(cellTexts(wrapper, 'reason')[1]).toContain('上游 502 过载')
    expect(cellTexts(wrapper, 'reason')[1]).toContain('server overloaded')
    expect(cellTexts(wrapper, 'at')[1]).toContain('2s前')
    expect(cellTexts(wrapper, 'reset').every((text) => text !== '—')).toBe(true)
    expect(wrapper.get('[data-test="cooldown-count"]').text()).toBe('4 个模型 · 3 个冷却中')
  })

  it('always shows every entry, with no collapse toggle', () => {
    const throttles = Object.fromEntries(['a', 'b', 'c', 'd', 'e', 'f'].map((m, i) => [m, rateLimit(-i - 1)]))
    const wrapper = mountPanel({ model_throttle_last: throttles })
    expect(wrapper.findAll('[data-test="cooldown-row"]')).toHaveLength(6)
    expect(wrapper.find('[data-test="cooldown-toggle"]').exists()).toBe(false)
  })

  it('flips rows to 已恢复 live as cooldowns expire, without removing them', async () => {
    const wrapper = mountPanel({ model_throttle_last: { 'gpt-5': overload(-2), 'gpt-4o': rateLimit(-10) } })
    vi.advanceTimersByTime(NOW_TICK_INTERVAL_MS)
    await nextTick()
    expect(cellTexts(wrapper, 'state')).toEqual(['已恢复', '冷却中 · 剩 15s'])

    vi.advanceTimersByTime(NOW_TICK_INTERVAL_MS * 4)
    await nextTick()
    expect(cellTexts(wrapper, 'state')).toEqual(['已恢复', '已恢复'])
    expect(wrapper.get('[data-test="cooldown-count"]').text()).toBe('2 个模型 · 0 个冷却中')
  })

  it('shows the empty / load-failed states instead of a table', () => {
    expect(mountPanel({}).find('[data-test="cooldown-empty"]').exists()).toBe(true)
    const failed = mountPanel(null, true)
    expect(failed.find('[data-test="cooldown-load-failed"]').exists()).toBe(true)
    expect(failed.find('[data-test="cooldown-table"]').exists()).toBe(false)
  })
})
