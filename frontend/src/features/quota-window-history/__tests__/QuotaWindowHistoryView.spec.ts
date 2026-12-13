import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'

import { useRoute } from 'vue-router'

import HelpTooltip from '@/components/common/HelpTooltip.vue'
import Select from '@/components/common/Select.vue'
import type { QuotaWindowHistoryQuery, QuotaWindowHistoryRecord, QuotaWindowHistoryResponse } from '@/types'

import QuotaWindowHistoryView from '../QuotaWindowHistoryView.vue'

const { getQuotaWindowHistory, mainHistory, probeHistory, getById, listAccounts, routerPush, routerReplace } =
  vi.hoisted(() => ({
    getQuotaWindowHistory: vi.fn(),
    /** 带 window_type 的正式查询 */
    mainHistory: vi.fn(),
    /** 不带 window_type 的窗口可用性探测 */
    probeHistory: vi.fn(),
    getById: vi.fn(),
    listAccounts: vi.fn(),
    routerPush: vi.fn(),
    routerReplace: vi.fn()
  }))

vi.mock('@/api/admin', () => ({
  adminAPI: { accounts: { getQuotaWindowHistory, getById, list: listAccounts } }
}))

// 响应式假路由：push / replace 直接改 query，模拟「路由即状态」的真实回环
vi.mock('vue-router', async () => {
  const { reactive } = await import('vue')
  const route = reactive({ params: {} as Record<string, string>, query: {} as Record<string, string> })
  return { useRoute: () => route, useRouter: () => ({ push: routerPush, replace: routerReplace }) }
})

type RouteTarget = { name: string; query: Record<string, string> }

// 假路由是模块级共享的响应式对象：上一条用例的实例若不卸载，会继续响应 query 变化并发起导航
enableAutoUnmount(afterEach)
const route = useRoute() as unknown as { query: Record<string, string> }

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

function accountPage(items: Array<{ id: number; name: string }>) {
  return {
    items: items.map((item) => ({ ...item, platform: 'openai', type: 'oauth' })),
    total: items.length,
    page: 1,
    page_size: 1000,
    pages: 1
  }
}

beforeEach(() => {
  vi.clearAllMocks()
  route.query = { account: '7', window: '5h' }
  const navigate = (target: RouteTarget) => {
    route.query = { ...target.query }
  }
  routerPush.mockImplementation(navigate)
  routerReplace.mockImplementation(navigate)
  getQuotaWindowHistory.mockImplementation((id: number, query: QuotaWindowHistoryQuery) =>
    query.window_type ? mainHistory(id, query) : probeHistory(id, query)
  )
  probeHistory.mockResolvedValue(makeResponse({ items: [makeRecord()] }))
  mainHistory.mockResolvedValue(makeResponse())
  listAccounts.mockResolvedValue(accountPage([]))
  getById.mockResolvedValue({ id: 7, extra: {} })
})

const FUTURE = (offsetSec: number) => new Date(Date.now() + offsetSec * 1000).toISOString()

function cooldownEntries(count: number) {
  return Object.fromEntries(
    Array.from({ length: count }, (_, i) => [
      `gpt-5-${i}`,
      {
        rate_limited_at: FUTURE(-10),
        rate_limit_reset_at: FUTURE(300 + i),
        reason: 'upstream_429',
        status_code: 429,
        retry_after_seconds: 305,
        retry_after_source: 'header:retry-after',
        retry_after_applied: true,
        cooldown_seconds: 305
      }
    ])
  )
}

describe('QuotaWindowHistoryView', () => {
  it('requests the selected window and renders live + settled periods', async () => {
    mainHistory.mockResolvedValue(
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
    mainHistory.mockResolvedValue(makeResponse({ items: [makeRecord(), makeRecord({ id: 2, window_end: '2026-12-09T00:00:00Z' })] }))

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
    mainHistory.mockResolvedValue(
      makeResponse({ account_name: 'key-1', account_type: 'apikey', supported: false, supported_windows: [] })
    )

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.find('[data-test="unsupported-state"]').text()).toContain('key-1')
    expect(wrapper.find('[data-test="trend-card"]').exists()).toBe(false)
  })

  it('shows empty state when no period recorded yet', async () => {
    mainHistory.mockResolvedValue(makeResponse())
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('[data-test="empty-state"]').exists()).toBe(true)
  })

  it('shows error with retry', async () => {
    mainHistory.mockRejectedValueOnce(new Error('boom')).mockResolvedValueOnce(makeResponse())
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('[data-test="error-state"]').text()).toContain('boom')

    await wrapper.find('[data-test="retry-button"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="empty-state"]').exists()).toBe(true)
  })

  it('offers the by-model view through the view switch', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.find('[data-test="view-accounts"]').attributes('aria-selected')).toBe('true')
    await wrapper.find('[data-test="view-models"]').trigger('click')
    expect(routerPush).toHaveBeenCalledWith({ name: 'AdminQuotaWindows', query: { view: 'models' } })
  })

  it('switches window and account through the URL', async () => {
    listAccounts.mockResolvedValue(accountPage([{ id: 8, name: 'codex-b' }]))

    const wrapper = mountView()
    await flushPromises()

    expect(listAccounts).toHaveBeenCalledWith(1, 1000, { platform: 'openai', type: 'oauth', lite: '1' })
    await wrapper.find('[data-test="window-7d"]').trigger('click')
    expect(routerReplace).toHaveBeenCalledWith({ name: 'AdminQuotaWindows', query: { account: '7', window: '7d' } })
    await flushPromises()
    expect(getQuotaWindowHistory).toHaveBeenLastCalledWith(7, { window_type: '7d', limit: 60 })

    const select = wrapper.findComponent(Select)
    expect((select.props('options') as Array<{ label: string }>).map((o) => o.label)).toEqual([
      'codex-b · openai/oauth',
      'codex-oauth-01 · openai/oauth'
    ])
    expect(select.props('searchable')).toBe(true)
    select.vm.$emit('update:modelValue', 8)
    expect(routerPush).toHaveBeenCalledWith({ name: 'AdminQuotaWindows', query: { account: '8', window: '7d' } })
    await flushPromises()
    expect(getQuotaWindowHistory).toHaveBeenLastCalledWith(8, { window_type: '7d', limit: 60 })
    expect(getById).toHaveBeenLastCalledWith(8)
  })

  it('defaults to the first account when the URL has none', async () => {
    route.query = {}
    listAccounts.mockResolvedValue(accountPage([{ id: 12, name: 'zeta' }, { id: 9, name: 'alpha' }]))

    mountView()
    await flushPromises()

    expect(routerReplace).toHaveBeenCalledWith({ name: 'AdminQuotaWindows', query: { account: '9', window: '5h' } })
    expect(routerPush).not.toHaveBeenCalled()
    expect(getQuotaWindowHistory).toHaveBeenCalledWith(9, { window_type: '5h', limit: 60 })
  })

  it('shows a no-accounts state when nothing can be selected', async () => {
    route.query = {}
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.find('[data-test="no-accounts-state"]').exists()).toBe(true)
    expect(routerReplace).not.toHaveBeenCalled()
    expect(getQuotaWindowHistory).not.toHaveBeenCalled()
  })

  it('auto-selects 7d and disables 5h for accounts without a 5-hour limit', async () => {
    probeHistory.mockResolvedValue(makeResponse({ items: [makeRecord({ window_type: '7d' })] }))
    mainHistory.mockResolvedValue(makeResponse({ items: [makeRecord({ window_type: '7d' })] }))

    const wrapper = mountView()
    await flushPromises()

    expect(probeHistory).toHaveBeenCalledWith(7, { limit: 20 })
    expect(routerReplace).toHaveBeenCalledWith({ name: 'AdminQuotaWindows', query: { account: '7', window: '7d' } })
    expect(mainHistory).not.toHaveBeenCalledWith(7, expect.objectContaining({ window_type: '5h' }))
    expect(mainHistory).toHaveBeenCalledWith(7, { window_type: '7d', limit: 60 })
    expect(wrapper.find('[data-test="window-5h"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-test="window-7d"]').attributes('aria-checked')).toBe('true')
    expect(wrapper.findAll('[data-test="period-item"]')).toHaveLength(1)
  })

  it('keeps 5h selectable when the account has 5h data', async () => {
    probeHistory.mockResolvedValue(
      makeResponse({ items: [makeRecord({ window_type: '7d' }), makeRecord({ window_type: '5h' })] })
    )
    const wrapper = mountView()
    await flushPromises()

    expect(routerReplace).not.toHaveBeenCalled()
    expect(mainHistory).toHaveBeenCalledWith(7, { window_type: '5h', limit: 60 })
    expect(wrapper.find('[data-test="window-5h"]').attributes('disabled')).toBeUndefined()
  })

  it('explains missing 5-hour limits with an info tooltip next to the window tabs', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.find('[data-test="window-hint"]').exists()).toBe(true)
    expect(wrapper.findComponent(HelpTooltip).props('content')).toBe('admin.accounts.quotaWindowHistory.toolbar.windowHint')
  })

  it('lists recent per-model throttles as an always-expanded table after the period list, active highlighted', async () => {
    mainHistory.mockResolvedValue(makeResponse({ items: [makeRecord()] }))
    getById.mockResolvedValue({
      id: 7,
      extra: {
        model_throttle_last: {
          ...cooldownEntries(1),
          'recovered-502': {
            status_code: 502,
            reason: 'upstream_502_overloaded',
            retry_after_seconds: 305,
            retry_after_source: 'header:retry-after',
            retry_after_applied: false,
            cooldown_seconds: 5,
            rate_limited_at: FUTURE(-100),
            rate_limit_reset_at: FUTURE(-95)
          },
          ancient: { status_code: 429, rate_limited_at: FUTURE(-25 * 3600), rate_limit_reset_at: FUTURE(-25 * 3600 + 5) }
        },
        model_rate_limits: {
          'gpt-default': { rate_limited_at: FUTURE(-1), rate_limit_reset_at: FUTURE(4), reason: 'upstream_502_overloaded', retry_after_source: 'default' }
        }
      }
    })
    const wrapper = mountView()
    await flushPromises()

    expect(getById).toHaveBeenCalledWith(7)
    const html = wrapper.html()
    expect(html.indexOf('data-test="period-list"')).toBeLessThan(html.indexOf('data-test="cooldown-panel"'))
    expect(wrapper.find('[data-test="cooldown-toggle"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-test="cooldown-th"]')).toHaveLength(8)
    expect(wrapper.get('[data-test="cooldown-count"]').text()).toBe('admin.accounts.modelCooldown.panel.count 3 2')
    const rows = wrapper.findAll('[data-test="cooldown-row"]')
    expect(rows.map((r) => [r.attributes('data-kind'), r.attributes('data-active')])).toEqual([
      ['overload', 'true'],
      ['rate_limit', 'true'],
      ['overload', 'false']
    ])
    const cell = (i: number, name: string) => rows[i].get(`[data-test="cooldown-${name}"]`).text()
    // 最新的排最前：默认冷却的 502
    expect(cell(0, 'model')).toBe('gpt-default')
    expect(cell(0, 'code')).toBe('502')
    expect(cell(0, 'reason')).toBe('admin.accounts.modelCooldown.text.overload 502')
    expect(cell(0, 'suggested')).toBe('admin.accounts.modelCooldown.panel.noSuggestion')
    expect(cell(0, 'actual')).toBe('admin.accounts.modelCooldown.panel.defaultSeconds 5')
    expect(cell(1, 'suggested')).toBe('305s')
    expect(cell(1, 'actual')).toBe('305s')
    // 已过期的 502 仍保留：上游建议未采用 + 实际冷却，状态「已恢复」
    expect(cell(2, 'suggested')).toBe('admin.accounts.modelCooldown.panel.notApplied 305')
    expect(cell(2, 'actual')).toBe('5s')
    expect(cell(2, 'state')).toBe('admin.accounts.modelCooldown.panel.recovered')
    expect(wrapper.text()).not.toContain('ancient')
  })

  it('shows every cooldown entry without any collapse toggle', async () => {
    mainHistory.mockResolvedValue(makeResponse({ items: [makeRecord()] }))
    getById.mockResolvedValue({ id: 7, extra: { model_rate_limits: cooldownEntries(5) } })
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.find('[data-test="cooldown-count"]').text()).toContain('5')
    expect(wrapper.find('[data-test="cooldown-toggle"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-test="cooldown-row"]')).toHaveLength(5)
  })

  it('degrades the cooldown block only when the account fetch fails', async () => {
    mainHistory.mockResolvedValue(makeResponse())
    getById.mockRejectedValue(new Error('nope'))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('[data-test="empty-state"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="cooldown-load-failed"]').exists()).toBe(true)
  })
})
