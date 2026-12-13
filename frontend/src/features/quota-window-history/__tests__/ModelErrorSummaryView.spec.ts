import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { useRoute } from 'vue-router'

import type { ModelErrorItem, ModelErrorSummary } from '../model-summary/modelErrorSummary'
import ModelErrorSummaryView from '../model-summary/ModelErrorSummaryView.vue'
import QuotaWindowsPage from '../QuotaWindowsPage.vue'

const { apiGet, routerPush, routerReplace } = vi.hoisted(() => ({
  apiGet: vi.fn(),
  routerPush: vi.fn(),
  routerReplace: vi.fn()
}))

vi.mock('@/api/client', () => ({ apiClient: { get: apiGet } }))

// 响应式假路由：push / replace 直接改 query，模拟「路由即状态」
vi.mock('vue-router', async () => {
  const { reactive } = await import('vue')
  const route = reactive({ params: {} as Record<string, string>, query: {} as Record<string, string> })
  return { useRoute: () => route, useRouter: () => ({ push: routerPush, replace: routerReplace }) }
})

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) => (params ? `${key} ${Object.values(params).join(' ')}` : key)
    })
  }
})

enableAutoUnmount(afterEach)
const route = useRoute() as unknown as { query: Record<string, string> }
const NS = 'admin.accounts.quotaWindowHistory.modelSummary'

function model(overrides: Partial<ModelErrorItem> = {}): ModelErrorItem {
  return {
    model: 'gpt-5',
    total: 11,
    account_count: 2,
    count_429: 9,
    count_5xx: 2,
    count_other: 0,
    no_account_count: 4,
    last_at: '2026-12-12T11:59:00Z',
    accounts: [
      {
        account_id: 7,
        account_name: 'codex-01',
        platform: 'openai',
        total: 9,
        status_counts: { '429': 9 },
        last_at: '2026-12-12T11:59:00Z',
        last_message: 'Rate limit reached',
        cooling_down: true,
        cooldown_until: new Date(Date.now() + 125_000).toISOString()
      },
      {
        account_id: 8,
        account_name: '',
        platform: '',
        total: 2,
        status_counts: { '502': 2 },
        last_at: '2026-12-12T11:00:00Z',
        last_message: '',
        cooling_down: false
      }
    ],
    ...overrides
  }
}

function summary(models: ModelErrorItem[], truncated = false): ModelErrorSummary {
  return { since: '2026-12-11T12:00:00Z', until: '2026-12-12T12:00:00Z', truncated, models }
}

function mountView() {
  return mount(ModelErrorSummaryView, {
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
  route.query = { view: 'models' }
  const navigate = (target: { query: Record<string, string> }) => {
    route.query = { ...target.query }
  }
  routerPush.mockImplementation(navigate)
  routerReplace.mockImplementation(navigate)
  apiGet.mockResolvedValue({ data: summary([model()]) })
})

describe('ModelErrorSummaryView', () => {
  it('loads the last 24h by default and renders one row per model sorted by total', async () => {
    apiGet.mockResolvedValue({ data: summary([model({ model: 'small', total: 1 }), model()]) })
    const wrapper = mountView()
    await flushPromises()

    expect(apiGet).toHaveBeenCalledTimes(1)
    const [url, config] = apiGet.mock.calls[0]
    expect(url).toBe('/admin/ops/model-error-summary')
    const { since, until, platform } = config.params
    expect(Date.parse(until) - Date.parse(since)).toBe(24 * 3600_000)
    expect(platform).toBeUndefined()

    const rows = wrapper.findAll('[data-test="model-row"]')
    expect(rows.map((row) => row.attributes('data-model'))).toEqual(['gpt-5', 'small'])
    expect(rows[0].find('[data-test="model-total"]').text()).toBe('11')
    expect(rows[0].find('[data-test="model-429"]').text()).toBe('9')
    expect(rows[0].find('[data-test="model-5xx"]').text()).toBe('2')
    expect(rows[0].find('[data-test="model-no-account"]').text()).toBe('4')
    expect(wrapper.find('[data-test="model-detail"]').exists()).toBe(false)
  })

  it('expands a model into its account table with badges, links and live cooldown', async () => {
    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-test="model-row"]').trigger('click')
    const accounts = wrapper.findAll('[data-test="account-row"]')
    expect(accounts).toHaveLength(2)

    const link = JSON.parse(accounts[0].find('[data-test="account-link"]').attributes('data-to') ?? '{}')
    expect(link).toEqual({ name: 'AdminQuotaWindows', query: { account: '7', window: '5h' } })
    expect(accounts[0].find('[data-test="status-badge"]').text()).toBe('429 × 9')
    expect(accounts[0].attributes('data-cooling')).toBe('true')
    expect(accounts[0].find('[data-test="account-cooldown"]').text()).toMatch(new RegExp(`^${NS}.accounts.cooling 2m 0[45]s$`))
    expect(accounts[0].find('[data-test="account-last-error"]').text()).toBe('Rate limit reached')

    // 已删除账号：名字退回 #id，平台与摘要显示占位符
    expect(accounts[1].find('[data-test="account-link"]').text()).toBe(`${NS}.accounts.deleted 8`)
    expect(accounts[1].find('[data-test="status-badge"]').attributes('data-tone')).toBe('server')
    expect(accounts[1].find('[data-test="account-cooldown"]').text()).toBe(`${NS}.accounts.notCooling`)

    await wrapper.find('[data-test="model-toggle"]').trigger('click')
    expect(wrapper.find('[data-test="model-detail"]').exists()).toBe(false)
  })

  it('stores range and platform in the URL and reloads with them', async () => {
    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-test="range-7d"]').trigger('click')
    expect(routerReplace).toHaveBeenLastCalledWith({ name: 'AdminQuotaWindows', query: { view: 'models', range: '7d' } })
    await flushPromises()
    const { since, until } = apiGet.mock.calls[1][1].params
    expect(Date.parse(until) - Date.parse(since)).toBe(7 * 24 * 3600_000)

    route.query = { view: 'models', range: '7d', platform: 'grok' }
    await flushPromises()
    expect(apiGet.mock.calls[2][1].params.platform).toBe('grok')
    expect(wrapper.find('[data-test="range-7d"]').attributes('aria-checked')).toBe('true')
  })

  it('shows loading, empty and truncated states', async () => {
    let resolve: (value: unknown) => void = () => {}
    apiGet.mockReturnValue(new Promise((r) => (resolve = r)))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('[data-test="loading-state"]').exists()).toBe(true)

    resolve({ data: summary([]) })
    await flushPromises()
    expect(wrapper.find('[data-test="empty-state"]').exists()).toBe(true)

    apiGet.mockResolvedValue({ data: summary([model()], true) })
    await wrapper.find('[data-test="refresh-button"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="truncated-notice"]').exists()).toBe(true)
  })

  it('shows an error with retry', async () => {
    apiGet.mockRejectedValueOnce(new Error('boom'))
    const wrapper = mountView()
    await flushPromises()

    const error = wrapper.find('[data-test="error-state"]')
    expect(error.text()).toContain('boom')
    await error.find('[data-test="retry-button"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="error-state"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-test="model-row"]')).toHaveLength(1)
  })
})

describe('QuotaWindowsPage', () => {
  function mountPage() {
    return mount(QuotaWindowsPage, {
      global: {
        stubs: {
          QuotaWindowHistoryView: { template: '<div data-test="accounts-view" />' },
          ModelErrorSummaryView: { template: '<div data-test="models-view" />' }
        }
      }
    })
  }

  it('switches views by ?view=', async () => {
    route.query = {}
    const wrapper = mountPage()
    expect(wrapper.find('[data-test="accounts-view"]').exists()).toBe(true)

    route.query = { view: 'models' }
    await flushPromises()
    expect(wrapper.find('[data-test="models-view"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="accounts-view"]').exists()).toBe(false)
  })

  it('view switch pushes the other view and ignores the current one', async () => {
    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-test="view-models"]').trigger('click')
    expect(routerPush).not.toHaveBeenCalled()
    await wrapper.find('[data-test="view-accounts"]').trigger('click')
    expect(routerPush).toHaveBeenCalledWith({ name: 'AdminQuotaWindows', query: {} })
  })
})
