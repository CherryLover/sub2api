import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import AccountStatsModal from '../AccountStatsModal.vue'
import type { Account, AccountUsageStatsResponse } from '@/types'

const { getStats } = vi.hoisted(() => ({
  getStats: vi.fn()
}))

vi.mock('vue-chartjs', () => ({
  Line: {
    name: 'Line',
    props: ['data', 'options'],
    template: '<canvas data-testid="line-chart" />'
  }
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      getStats
    }
  }
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) => {
        if (params && 'days' in params) return `${key}:${params.days}`
        return key
      }
    })
  }
})

function makeAccount(overrides: Partial<Account> = {}): Account {
  return {
    id: 42,
    name: 'Claude Pro #1',
    platform: 'anthropic',
    type: 'oauth',
    proxy_id: null,
    concurrency: 5,
    priority: 1,
    status: 'active',
    error_message: null,
    last_used_at: null,
    expires_at: null,
    auto_pause_on_expired: true,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-03-01T00:00:00Z',
    schedulable: true,
    rate_limited_at: null,
    rate_limit_reset_at: null,
    overload_until: null,
    temp_unschedulable_until: null,
    temp_unschedulable_reason: null,
    session_window_start: null,
    session_window_end: null,
    session_window_status: null,
    ...overrides
  }
}

function makeBaseStats(overrides: Partial<AccountUsageStatsResponse> = {}): AccountUsageStatsResponse {
  return {
    history: [
      {
        date: '2026-03-16',
        label: '03-16',
        requests: 120,
        tokens: 240000,
        cost: 3.2,
        actual_cost: 3.2,
        user_cost: 4.8
      }
    ],
    summary: {
      days: 30,
      actual_days_used: 12,
      total_cost: 38.4,
      total_user_cost: 57.6,
      total_standard_cost: 38.4,
      total_requests: 1440,
      total_tokens: 2880000,
      avg_daily_cost: 3.2,
      avg_daily_user_cost: 4.8,
      avg_daily_requests: 120,
      avg_daily_tokens: 240000,
      avg_duration_ms: 850,
      today: {
        date: '2026-03-17',
        cost: 2.1,
        user_cost: 3.15,
        requests: 80,
        tokens: 160000
      },
      highest_cost_day: {
        date: '2026-03-10',
        label: '03-10',
        cost: 6.5,
        user_cost: 9.75,
        requests: 210
      },
      highest_request_day: {
        date: '2026-03-10',
        label: '03-10',
        requests: 210,
        cost: 6.5,
        user_cost: 9.75
      }
    },
    models: [],
    endpoints: [],
    upstream_endpoints: [],
    ...overrides
  }
}

const commonStubs = {
  BaseDialog: {
    props: ['show', 'title', 'width'],
    template: '<div v-if="show"><slot /><slot name="footer" /></div>'
  },
  LoadingSpinner: { template: '<div data-testid="loading" />' },
  ModelDistributionChart: { template: '<div data-testid="model-chart" />' },
  EndpointDistributionChart: { template: '<div data-testid="endpoint-chart" />' },
  AccountStatusIndicator: { template: '<div data-testid="status-indicator" />' },
  Icon: { template: '<span />' },
  Line: { template: '<canvas data-testid="line-chart" />' }
}

describe('AccountStatsModal', () => {
  beforeEach(() => {
    getStats.mockReset()
  })

  it('展示 all_time 自创建至今累计总览与 windows 统一时间窗口表', async () => {
    getStats.mockResolvedValue(
      makeBaseStats({
        all_time: {
          total_requests: 9876,
          total_tokens: 15_500_000,
          input_tokens: 6_000_000,
          output_tokens: 2_500_000,
          cache_read_tokens: 5_000_000,
          cache_creation_tokens: 2_000_000,
          total_cost: 123.45,
          total_user_cost: 185.2,
          total_standard_cost: 123.45,
          actual_days_used: 45,
          first_used_at: '2026-01-05T08:30:00Z',
          last_used_at: '2026-03-17T10:15:00Z',
          account_created_at: '2026-01-01T00:00:00Z'
        },
        windows: [
          {
            key: '5h',
            active: true,
            window_start: '2026-03-17T06:00:00Z',
            window_end: '2026-03-17T11:00:00Z',
            resets_at: '2026-03-17T11:00:00Z',
            utilization: 42,
            requests: 25,
            tokens: 125000,
            input_tokens: 50000,
            output_tokens: 25000,
            cache_read_tokens: 40000,
            cache_creation_tokens: 10000,
            cost: 1.25,
            user_cost: 1.88,
            standard_cost: 1.25
          },
          {
            key: '7d',
            active: true,
            window_start: '2026-03-10T11:00:00Z',
            window_end: '2026-03-17T11:00:00Z',
            resets_at: '2026-03-17T11:00:00Z',
            utilization: 88,
            requests: 0,
            tokens: 0,
            cost: 0,
            user_cost: 0,
            standard_cost: 0
          },
          {
            key: 'today',
            active: true,
            window_start: '2026-03-17T00:00:00Z',
            window_end: '2026-03-17T11:00:00Z',
            requests: 80,
            tokens: 160000,
            cost: 2.1,
            user_cost: 3.15,
            standard_cost: 2.1
          },
          {
            key: '30d',
            active: true,
            window_start: '2026-02-15T00:00:00Z',
            window_end: '2026-03-17T11:00:00Z',
            requests: 1440,
            tokens: 2880000,
            cost: 38.4,
            user_cost: 57.6,
            standard_cost: 38.4
          }
        ]
      })
    )

    const wrapper = mount(AccountStatsModal, {
      props: {
        show: false,
        account: makeAccount()
      },
      global: { stubs: commonStubs }
    })

    await wrapper.setProps({ show: true })
    await flushPromises()

    expect(getStats).toHaveBeenCalledWith(42, 30)

    const allTimeSection = wrapper.get('[data-testid="account-all-time-section"]')
    expect(allTimeSection.get('[data-testid="all-time-requests"]').text()).toBe(
      (9876).toLocaleString()
    )
    expect(allTimeSection.get('[data-testid="all-time-tokens"]').text()).toBe('15.50M')
    expect(allTimeSection.get('[data-testid="all-time-cost"]').text()).toBe('$123.45')
    expect(allTimeSection.text()).toContain('$185.20')
    expect(allTimeSection.text()).toContain('admin.accounts.stats.daysUnit:45')
    expect(allTimeSection.text()).toContain('6.00M')
    expect(allTimeSection.text()).toContain('2.50M')
    expect(allTimeSection.text()).toContain('5.00M')
    expect(allTimeSection.text()).toContain('2.00M')

    const windowsSection = wrapper.get('[data-testid="account-windows-section"]')
    const row5h = windowsSection.get('[data-testid="window-row-5h"]')
    expect(row5h.text()).toContain('admin.accounts.stats.windowNames.5h')
    expect(row5h.text()).toContain('42%')
    expect(row5h.text()).toContain('25')
    expect(row5h.text()).toContain('125.00K')
    expect(row5h.text()).toContain('$1.25')
    expect(row5h.text()).toContain('$1.88')

    const row7d = windowsSection.get('[data-testid="window-row-7d"]')
    expect(row7d.text()).toContain('admin.accounts.stats.windowNames.7d')
    expect(row7d.text()).toContain('88%')
    expect(row7d.text()).toContain('0')

    expect(windowsSection.find('[data-testid="window-row-today"]').exists()).toBe(true)
    expect(windowsSection.find('[data-testid="window-row-30d"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('无 all_time 与 windows 字段时优雅降级不报错', async () => {
    getStats.mockResolvedValue(makeBaseStats())

    const wrapper = mount(AccountStatsModal, {
      props: {
        show: false,
        account: makeAccount()
      },
      global: { stubs: commonStubs }
    })

    await wrapper.setProps({ show: true })
    await flushPromises()

    expect(wrapper.find('[data-testid="account-all-time-section"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="account-windows-section"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('$38.40')
    wrapper.unmount()
  })

  it('零请求账号的 all_time 优雅展示 0 与占位符', async () => {
    getStats.mockResolvedValue(
      makeBaseStats({
        all_time: {
          total_requests: 0,
          total_tokens: 0,
          input_tokens: 0,
          output_tokens: 0,
          cache_read_tokens: 0,
          cache_creation_tokens: 0,
          total_cost: 0,
          total_user_cost: 0,
          total_standard_cost: 0,
          actual_days_used: 0,
          first_used_at: null,
          last_used_at: null,
          account_created_at: '2026-03-17T00:00:00Z'
        }
      })
    )

    const wrapper = mount(AccountStatsModal, {
      props: {
        show: false,
        account: makeAccount()
      },
      global: { stubs: commonStubs }
    })

    await wrapper.setProps({ show: true })
    await flushPromises()

    const allTimeSection = wrapper.get('[data-testid="account-all-time-section"]')
    expect(allTimeSection.get('[data-testid="all-time-requests"]').text()).toBe('0')
    expect(allTimeSection.get('[data-testid="all-time-tokens"]').text()).toBe('0')
    expect(allTimeSection.text()).toContain('-')
    wrapper.unmount()
  })
})
