import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import UsageProgressBar from '../UsageProgressBar.vue'

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key
    })
  }
})

describe('UsageProgressBar', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-03-17T00:00:00Z'))
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('showNowWhenIdle=true 且利用率为 0 时显示“现在”', () => {
    const wrapper = mount(UsageProgressBar, {
      props: {
        label: '5h',
        utilization: 0,
        resetsAt: '2026-03-17T02:30:00Z',
        showNowWhenIdle: true,
        color: 'indigo'
      }
    })

    expect(wrapper.text()).toContain('usage.resetNow')
    expect(wrapper.text()).not.toContain('2h 30m')
  })

  it('showNowWhenIdle=true 但利用率大于 0 时显示倒计时', () => {
    const wrapper = mount(UsageProgressBar, {
      props: {
        label: '7d',
        utilization: 12,
        resetsAt: '2026-03-17T02:30:00Z',
        showNowWhenIdle: true,
        color: 'emerald'
      }
    })

    expect(wrapper.text()).toContain('2h 30m')
    expect(wrapper.text()).not.toContain('usage.resetNow')
    expect(wrapper.text()).not.toContain('usage.resetPending')
  })

  it('showNowWhenIdle=false 时保持原有倒计时行为', () => {
    const wrapper = mount(UsageProgressBar, {
      props: {
        label: '1d',
        utilization: 0,
        resetsAt: '2026-03-17T02:30:00Z',
        showNowWhenIdle: false,
        color: 'indigo'
      }
    })

    expect(wrapper.text()).toContain('2h 30m')
    expect(wrapper.text()).not.toContain('usage.resetNow')
  })

  it('resetsAt 已过期且利用率大于 0 时显示「待刷新」', () => {
    const wrapper = mount(UsageProgressBar, {
      props: {
        label: '5h',
        utilization: 53,
        // 早于 fake system time 2026-03-17T00:00:00Z
        resetsAt: '2026-03-16T22:00:00Z',
        color: 'indigo'
      }
    })

    expect(wrapper.text()).toContain('usage.resetPending')
    expect(wrapper.text()).not.toContain('usage.resetNow')
  })

  it('resetsAt 已过期且利用率为 0 时仍显示「现在」', () => {
    const wrapper = mount(UsageProgressBar, {
      props: {
        label: '5h',
        utilization: 0,
        resetsAt: '2026-03-16T22:00:00Z',
        color: 'indigo'
      }
    })

    expect(wrapper.text()).toContain('usage.resetNow')
    expect(wrapper.text()).not.toContain('usage.resetPending')
  })

  it('剩余容量模式在 100% 时显示满格绿色', () => {
    const wrapper = mount(UsageProgressBar, {
      props: {
        label: 'Req',
        utilization: 100,
        remainingCapacity: true,
        color: 'indigo'
      }
    })

    expect(wrapper.text()).toContain('100%')
    expect(wrapper.get('.h-1\\.5 > div').attributes('style')).toContain('width: 100%')
    expect(wrapper.get('.h-1\\.5 > div').classes()).toContain('bg-green-500')
  })

  it('剩余容量模式在低量和耗尽时缩短并变红', async () => {
    const wrapper = mount(UsageProgressBar, {
      props: {
        label: 'Req',
        utilization: 15,
        remainingCapacity: true,
        color: 'indigo'
      }
    })

    expect(wrapper.text()).toContain('15%')
    expect(wrapper.get('.h-1\\.5 > div').attributes('style')).toContain('width: 15%')
    expect(wrapper.get('.h-1\\.5 > div').classes()).toContain('bg-red-500')

    await wrapper.setProps({ utilization: 0 })

    expect(wrapper.text()).toContain('0%')
    expect(wrapper.get('.h-1\\.5 > div').attributes('style')).toContain('width: 0%')
    expect(wrapper.get('.h-1\\.5 > div').classes()).toContain('bg-red-500')
  })

  it('默认利用率模式仍把超限显示为满格红色', () => {
    const wrapper = mount(UsageProgressBar, {
      props: {
        label: '5h',
        utilization: 120,
        color: 'indigo'
      }
    })

    expect(wrapper.text()).toContain('120%')
    expect(wrapper.get('.h-1\\.5 > div').attributes('style')).toContain('width: 100%')
    expect(wrapper.get('.h-1\\.5 > div').classes()).toContain('bg-red-500')
  })

  it('悬停时通过 Teleport 展示精确请求数、Token 细分、时间范围与费用', async () => {
    const wrapper = mount(UsageProgressBar, {
      attachTo: document.body,
      props: {
        label: '7d',
        utilization: 45,
        resetsAt: '2026-03-20T00:00:00Z',
        color: 'emerald',
        windowStats: {
          requests: 12345,
          tokens: 987654,
          input_tokens: 400000,
          output_tokens: 187654,
          cache_read_tokens: 300000,
          cache_creation_tokens: 100000,
          cost: 12.34,
          user_cost: 18.5,
          standard_cost: 12.34,
          window_start: '2026-03-13T00:00:00Z',
          window_end: '2026-03-17T00:00:00Z'
        }
      }
    })

    expect(document.body.querySelector('[data-testid="usage-progress-tooltip"]')).toBeNull()

    await wrapper.trigger('mouseenter')

    const tooltip = document.body.querySelector('[data-testid="usage-progress-tooltip"]')
    expect(tooltip).not.toBeNull()
    const text = tooltip?.textContent || ''
    expect(text).toContain('7d')
    expect(text).toContain('45%')
    expect(text).toContain((12345).toLocaleString())
    expect(text).toContain((987654).toLocaleString())
    expect(text).toContain('$12.34')
    expect(text).toContain('$18.50')
    expect(text).toContain('~')
    expect(
      document.body.querySelector('[data-testid="usage-tooltip-token-breakdown"]')
    ).not.toBeNull()

    await wrapper.trigger('mouseleave')
    expect(document.body.querySelector('[data-testid="usage-progress-tooltip"]')).toBeNull()
    wrapper.unmount()
  })

  it('windowStats 请求数为 0 时悬停 Tooltip 仍清晰展示 0 次请求', async () => {
    const wrapper = mount(UsageProgressBar, {
      attachTo: document.body,
      props: {
        label: '5h',
        utilization: 0,
        resetsAt: '2026-03-17T05:00:00Z',
        color: 'indigo',
        windowStats: {
          requests: 0,
          tokens: 0,
          cost: 0,
          user_cost: 0,
          window_start: '2026-03-17T00:00:00Z',
          window_end: '2026-03-17T00:00:00Z'
        }
      }
    })

    await wrapper.trigger('mouseenter')

    const reqEl = document.body.querySelector('[data-testid="usage-tooltip-requests"]')
    expect(reqEl?.textContent?.trim()).toBe('0')
    expect(
      document.body.querySelector('[data-testid="usage-tooltip-token-breakdown"]')
    ).toBeNull()

    wrapper.unmount()
  })
})
