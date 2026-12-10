import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'

import AccountCooldownNotice from '../AccountCooldownNotice.vue'
import { NOW_TICK_INTERVAL_MS, _resetNowTick } from '@/composables/useNowTick'
import type { Account } from '@/types'

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) =>
        params ? `${key}|${Object.values(params).join(',')}` : key
    })
  }
})

vi.mock('@/utils/format', async () => {
  const actual = await vi.importActual<typeof import('@/utils/format')>('@/utils/format')
  return { ...actual, formatTime: (value: string) => `T(${value})` }
})

const T0 = Date.UTC(2026, 11, 10, 3, 15, 0)
const at = (offsetSec: number) => new Date(T0 + offsetSec * 1000).toISOString()

const mountNotice = (extra: Record<string, unknown>) =>
  mount(AccountCooldownNotice, { props: { account: { id: 1, extra } as unknown as Account } })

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

  it('renders nothing without any cooldown data', () => {
    expect(mountNotice({}).find('[data-test="cooldown-notice"]').exists()).toBe(false)
  })

  it('shows the latest 429: status, upstream wait + source, until + countdown, blocked models', () => {
    const wrapper = mountNotice({
      last_cooldown_event: {
        model: 'gpt-5',
        status_code: 429,
        reason: 'upstream_429',
        retry_after_seconds: 305,
        retry_after_source: 'header:retry-after',
        rate_limited_at: at(0),
        rate_limit_reset_at: at(305),
        message: 'slow down'
      },
      model_rate_limits: {
        'gpt-5': { rate_limited_at: at(0), rate_limit_reset_at: at(305) },
        'gpt-4o': { rate_limited_at: at(0), rate_limit_reset_at: at(5) }
      }
    })

    const notice = wrapper.find('[data-test="cooldown-notice"]')
    expect(notice.attributes('data-state')).toBe('active')
    expect(notice.attributes('title')).toBe('slow down')
    expect(wrapper.find('[data-test="cooldown-status"]').text()).toBe('429')
    expect(wrapper.find('[data-test="cooldown-wait"]').text()).toBe(
      'admin.accounts.modelCooldown.notice.wait|305 · header:retry-after'
    )
    const until = wrapper.find('[data-test="cooldown-until"]').text()
    expect(until).toContain(`T(${at(305)})`)
    expect(until).toContain('admin.accounts.modelCooldown.notice.remaining|5m 05s')
    const models = wrapper.findAll('[data-test="cooldown-model"]').map((n) => n.findAll('span').map((s) => s.text()))
    expect(models).toEqual([
      ['gpt-4o', '5s'],
      ['gpt-5', '5m 05s']
    ])
  })

  it('labels a default wait as 默认冷却 with the actual (configurable) duration', () => {
    const wrapper = mountNotice({
      last_cooldown_event: {
        model: 'gpt-5',
        status_code: 502,
        retry_after_source: 'default',
        rate_limited_at: at(0),
        rate_limit_reset_at: at(30)
      }
    })
    expect(wrapper.find('[data-test="cooldown-status"]').text()).toBe('502')
    expect(wrapper.find('[data-test="cooldown-wait"]').text()).toBe('admin.accounts.modelCooldown.notice.waitDefault|30')

    const unknown = mountNotice({ last_cooldown_event: { model: 'gpt-5', retry_after_source: 'default' } })
    expect(unknown.find('[data-test="cooldown-wait"]').text()).toBe('admin.accounts.modelCooldown.notice.waitDefaultUnknown')
  })

  it('greys out as 已恢复 once every cooldown expired', async () => {
    const wrapper = mountNotice({
      last_cooldown_event: { model: 'gpt-5', reason: 'upstream_429', rate_limited_at: at(-1), rate_limit_reset_at: at(4) },
      model_rate_limits: { 'gpt-5': { rate_limited_at: at(-1), rate_limit_reset_at: at(4) } }
    })
    expect(wrapper.find('[data-test="cooldown-recovered"]').exists()).toBe(false)

    vi.advanceTimersByTime(NOW_TICK_INTERVAL_MS)
    await nextTick()

    expect(wrapper.find('[data-test="cooldown-notice"]').attributes('data-state')).toBe('recovered')
    expect(wrapper.find('[data-test="cooldown-recovered"]').text()).toBe('admin.accounts.modelCooldown.notice.recovered')
    expect(wrapper.find('[data-test="cooldown-until"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="cooldown-models"]').exists()).toBe(false)
    // 旧记录无 status_code：从 reason 推出 429
    expect(wrapper.find('[data-test="cooldown-status"]').text()).toBe('429')
  })

  it('still lists blocked models for legacy data without last_cooldown_event', () => {
    const wrapper = mountNotice({ model_rate_limits: { 'claude-opus-5': { rate_limit_reset_at: at(60) } } })
    expect(wrapper.find('[data-test="cooldown-status"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="cooldown-model"]').findAll('span').map((s) => s.text())).toEqual([
      'claude-opus-5',
      '1m 00s'
    ])
  })
})
