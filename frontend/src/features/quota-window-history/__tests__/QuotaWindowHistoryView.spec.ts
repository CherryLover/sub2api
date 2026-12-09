import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import type { QuotaWindowHistoryRecord, QuotaWindowHistoryResponse } from '@/types'

import QuotaWindowHistoryView from '../QuotaWindowHistoryView.vue'

const { getQuotaWindowHistory, listAccounts, routerPush, routerReplace, routeState } = vi.hoisted(() => ({
  getQuotaWindowHistory: vi.fn(),
  listAccounts: vi.fn(),
  routerPush: vi.fn(),
  routerReplace: vi.fn(),
  routeState: { params: { id: '7' }, query: { window: '5h' } as Record<string, string> }
}))

vi.mock('@/api/admin', () => ({
  adminAPI: { accounts: { getQuotaWindowHistory, list: listAccounts } }
}))

vi.mock('vue-router', () => ({
  useRoute: () => routeState,
  useRouter: () => ({ push: routerPush, replace: routerReplace })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) =>
        params ? `${key} ${Object.values(params).join(' ')}` : key
    })
  }
})

vi.mock('vue-chartjs', () => ({
  Line: {
    props: ['data', 'options'],
    template: '<div data-test="line-chart">{{ JSON.stringify(data.datasets.map((d) => d.data)) }}</div>'
  }
}))

function makeRecord(overrides: Partial<QuotaWindowHistoryRecord> = {}): QuotaWindowHistoryRecord {
  return {
    id: 1,
    account_id: 7,
    platform: 'openai',
    window_type: '5h',
    window_start: '2026-12-09T00:00:00Z',
    window_end: '2026-12-09T05:00:00Z',
    peak_utilization: 80,
    last_utilization: 80,
    pause_triggered: false,
    total_requests: 40,
    total_tokens: 80000,
    input_tokens: 50000,
    output_tokens: 20000,
    cache_read_tokens: 8000,
    cache_creation_tokens: 2000,
    total_cost: 4,
    total_user_cost: 4.8,
    model_breakdown: [
      {
        model: 'gpt-5',
        upstream_model: 'gpt-5-codex',
        requests: 30,
        total_tokens: 60000,
        input_tokens: 40000,
        output_tokens: 15000,
        cache_read_tokens: 4000,
        cache_creation_tokens: 1000,
        cost: 3,
        user_cost: 3.6
      },
      {
        model: 'gpt-5-mini',
        requests: 10,
        total_tokens: 20000,
        input_tokens: 10000,
        output_tokens: 5000,
        cache_read_tokens: 4000,
        cache_creation_tokens: 1000,
        cost: 1,
        user_cost: 1.2
      }
    ],
    status: 'settled',
    created_at: '2026-12-09T00:10:00Z',
    updated_at: '2026-12-09T05:02:10Z',
    estimated_full_requests: 50,
    estimated_full_tokens: 100000,
    estimated_full_cost: 5,
    ...overrides
  }
}

function makeResponse(overrides: Partial<QuotaWindowHistoryResponse> = {}): QuotaWindowHistoryResponse {
  return {
    account_id: 7,
    account_name: 'codex-oauth-01',
    platform: 'openai',
    account_type: 'oauth',
    supported: true,
    supported_windows: ['5h', '7d'],
    items: [],
    ...overrides
  }
}

function mountView() {
  return mount(QuotaWindowHistoryView, {
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        RouterLink: { props: ['to'], template: '<a :data-to="JSON.stringify(to)"><slot /></a>' }
      }
    }
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  routeState.params = { id: '7' }
  routeState.query = { window: '5h' }
  listAccounts.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 1000, pages: 1 })
})

describe('QuotaWindowHistoryView', () => {
  it('requests the selected window and renders live + settled periods', async () => {
    getQuotaWindowHistory.mockResolvedValue(
      makeResponse({
        items: [
          makeRecord({ id: 0, status: 'active', window_end: '2026-12-09T10:00:00Z', window_start: '2026-12-09T05:00:00Z', peak_utilization: 3, estimated_full_tokens: null }),
          makeRecord({ pause_triggered: true }),
          makeRecord({ id: 2, window_end: '2026-12-09T00:00:00Z', window_start: '2026-12-08T19:00:00Z', estimated_full_tokens: 140000 }),
          makeRecord({ id: 3, window_end: '2026-12-08T19:00:00Z', window_start: '2026-12-08T14:00:00Z', estimated_full_tokens: 150000 })
        ]
      })
    )

    const wrapper = mountView()
    await flushPromises()

    expect(getQuotaWindowHistory).toHaveBeenCalledWith(7, { window_type: '5h', limit: 60 })
    const periods = wrapper.findAll('[data-test="period-item"]')
    expect(periods).toHaveLength(4)
    expect(periods[0].attributes('data-status')).toBe('active')
    expect(periods[0].find('[data-test="period-full-tokens"]').text()).toBe(
      'admin.accounts.quotaWindowHistory.periods.notEstimated'
    )
    expect(periods[1].find('[data-test="period-paused"]').exists()).toBe(true)
    expect(periods[1].find('[data-test="period-full-tokens"]').text()).toBe('100.0K')

    // 最新封存期 100K 相对此前中位数 145K 下滑 31%，应提示缩水
    const drift = wrapper.find('[data-test="drift-summary"]')
    expect(drift.attributes('data-shrinking')).toBe('true')
    expect(wrapper.find('[data-test="drift-delta"]').text()).toContain('-31.0%')
  })

  it('expands the newest period with model breakdown and a usage link', async () => {
    getQuotaWindowHistory.mockResolvedValue(makeResponse({ items: [makeRecord(), makeRecord({ id: 2, window_end: '2026-12-09T00:00:00Z' })] }))

    const wrapper = mountView()
    await flushPromises()

    const details = wrapper.findAll('[data-test="period-detail"]')
    expect(details).toHaveLength(1)
    const rows = details[0].findAll('[data-test="model-row"]')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('gpt-5-codex')
    expect(rows.map((row) => row.find('[data-test="model-share"]').text())).toEqual(['75.0%', '25.0%'])

    const link = JSON.parse(details[0].find('[data-test="period-usage-link"]').attributes('data-to') ?? '{}')
    expect(link.path).toBe('/admin/usage')
    expect(link.query.account_id).toBe('7')
    expect(link.query.start_date).toMatch(/^\d{4}-\d{2}-\d{2}$/)

    await wrapper.findAll('[data-test="period-toggle"]')[1].trigger('click')
    expect(wrapper.findAll('[data-test="period-detail"]')).toHaveLength(2)
    await wrapper.findAll('[data-test="period-toggle"]')[0].trigger('click')
    expect(wrapper.findAll('[data-test="period-detail"]')).toHaveLength(1)
  })

  it('shows a friendly state for unsupported accounts', async () => {
    getQuotaWindowHistory.mockResolvedValue(
      makeResponse({ account_name: 'key-1', account_type: 'apikey', supported: false, supported_windows: [] })
    )

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.find('[data-test="unsupported-state"]').text()).toContain('key-1')
    expect(wrapper.find('[data-test="trend-card"]').exists()).toBe(false)
  })

  it('shows empty state when no period recorded yet', async () => {
    getQuotaWindowHistory.mockResolvedValue(makeResponse())
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('[data-test="empty-state"]').exists()).toBe(true)
  })

  it('shows error with retry', async () => {
    getQuotaWindowHistory.mockRejectedValueOnce(new Error('boom')).mockResolvedValueOnce(makeResponse())
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('[data-test="error-state"]').text()).toContain('boom')

    await wrapper.find('[data-test="retry-button"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="empty-state"]').exists()).toBe(true)
  })

  it('switches window and account through the URL', async () => {
    getQuotaWindowHistory.mockResolvedValue(makeResponse())
    listAccounts.mockImplementation(async (_page: number, _size: number, filters: { type: string }) => ({
      items:
        filters.type === 'oauth'
          ? [{ id: 8, name: 'claude-max', platform: 'anthropic', type: 'oauth' }]
          : [],
      total: 1,
      page: 1,
      page_size: 1000,
      pages: 1
    }))

    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-test="window-7d"]').trigger('click')
    expect(routerReplace).toHaveBeenCalledWith({
      name: 'AdminAccountQuotaWindows',
      params: { id: '7' },
      query: { window: '7d' }
    })

    const select = wrapper.find('[data-test="account-select"]')
    expect(select.findAll('option').map((o) => o.text())).toEqual([
      'claude-max · anthropic/oauth',
      'codex-oauth-01 · openai/oauth'
    ])
    await select.setValue('8')
    expect(routerPush).toHaveBeenCalledWith({
      name: 'AdminAccountQuotaWindows',
      params: { id: '8' },
      query: { window: '5h' }
    })
  })
})
