import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'

import zh from '@/i18n/locales/zh'
import AccountCooldownNotice from '../AccountCooldownNotice.vue'
import { NOW_TICK_INTERVAL_MS, _getNowTickState, _resetNowTick } from '@/composables/useNowTick'
import type { Account } from '@/types'

const { routerPush } = vi.hoisted(() => ({ routerPush: vi.fn() }))

vi.mock('vue-router', () => ({ useRouter: () => ({ push: routerPush }) }))

const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })

const T0 = Date.UTC(2026, 11, 10, 3, 15, 0)
const at = (offsetSec: number) => new Date(T0 + offsetSec * 1000).toISOString()

const mountNotice = (extra: Record<string, unknown>, attachTo?: HTMLElement) =>
  mount(AccountCooldownNotice, {
    props: { account: { id: 1, extra } as unknown as Account },
    global: { plugins: [i18n] },
    attachTo
  })

const rowTexts = (wrapper: ReturnType<typeof mountNotice>) =>
  wrapper.findAll('[data-test="throttle-row"]').map((row) => ({
    kind: row.attributes('data-kind'),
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
    routerPush.mockReset()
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

  it('lists only active cooldowns newest first; recovered models take no space', () => {
    const wrapper = mountNotice({
      model_throttle_last: {
        'gpt-5': overload(-2),
        'gpt-4o': rateLimit(-10),
        'o3': overload(-125)
      },
      model_rate_limits: { 'gpt-5': overload(-2), 'gpt-4o': rateLimit(-10) }
    })

    expect(rowTexts(wrapper)).toEqual([
      { kind: 'overload', status: '502', state: '剩 3s', detail: '2s前 · 上游建议 305s（未采用） · 实际冷却 5s' },
      { kind: 'rate_limit', status: '429', state: '剩 20s', detail: '10s前 · 按上游 30s 冷却' }
    ])
    expect(wrapper.text()).not.toContain('o3')
    expect(wrapper.text()).not.toContain('已恢复')
    expect(wrapper.findAll('[data-test="throttle-row"]')[1].attributes('title')).toContain('上游 429 限流 · 按上游 30s 冷却')
    expect(wrapper.find('[data-test="throttle-more"]').exists()).toBe(false)
  })

  it('renders nothing when every throttle has already recovered', () => {
    const wrapper = mountNotice({ model_throttle_last: { a: overload(-60), b: rateLimit(-600) } })
    expect(wrapper.find('[data-test="cooldown-notice"]').exists()).toBe(false)
  })

  it('drops rows live as cooldowns expire, then disappears without a refresh', async () => {
    const wrapper = mountNotice({
      model_throttle_last: { a: overload(-1), b: rateLimit(-20), c: rateLimit(-5), d: rateLimit(-2), e: overload(-3) }
    })
    expect(wrapper.findAll('[data-test="throttle-row"]')).toHaveLength(3)
    expect(wrapper.get('[data-test="throttle-more"]').text()).toBe('+2 个模型')

    // 5s 后两个 502（a、e）到期：剩 b / c / d 三个 429，「+N」随之消失
    vi.advanceTimersByTime(NOW_TICK_INTERVAL_MS)
    await nextTick()
    expect(wrapper.findAll('[data-test="throttle-row"]').map((r) => r.attributes('data-kind'))).toEqual([
      'rate_limit',
      'rate_limit',
      'rate_limit'
    ])
    expect(wrapper.find('[data-test="throttle-more"]').exists()).toBe(false)

    vi.advanceTimersByTime(NOW_TICK_INTERVAL_MS * 6)
    await nextTick()
    expect(wrapper.find('[data-test="cooldown-notice"]').exists()).toBe(false)
  })

  it('navigates to the account quota window page on click without bubbling to the row', async () => {
    const host = document.createElement('div')
    const rowClick = vi.fn()
    host.addEventListener('click', rowClick)
    document.body.appendChild(host)
    const wrapper = mountNotice({ model_rate_limits: { 'gpt-5': rateLimit(-1) } }, host)

    const notice = wrapper.get('[data-test="cooldown-notice"]')
    expect(notice.element.tagName).toBe('BUTTON')
    expect(notice.attributes('type')).toBe('button')
    expect(notice.attributes('aria-label')).toBe('1 个模型冷却中，查看限流情况')

    await notice.trigger('click')
    expect(routerPush).toHaveBeenCalledWith(
      expect.objectContaining({ name: 'AdminQuotaWindows', query: expect.objectContaining({ account: '1' }) })
    )
    expect(rowClick).not.toHaveBeenCalled()

    wrapper.unmount()
    host.remove()
  })

  it('releases the shared clock on unmount', () => {
    const wrapper = mountNotice({ model_rate_limits: { 'gpt-5': rateLimit(-1) } })
    expect(_getNowTickState().running).toBe(true)
    wrapper.unmount()
    expect(_getNowTickState()).toMatchObject({ subscribers: 0, running: false })
  })

  it('drops throttles older than 24h', () => {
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
