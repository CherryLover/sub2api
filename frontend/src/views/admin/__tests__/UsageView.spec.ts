import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { defineComponent, reactive, ref } from 'vue'

enableAutoUnmount(afterEach)

import UsageView from '../UsageView.vue'

const { list, exportList, getStats, getSnapshotV2, getById, accountGetById, getModelStats, listErrorLogs, getErrorLogsSummary, routerReplace, aoaToSheet, sheetAddAoa, saveAs, xlsxWrite, showError } = vi.hoisted(() => {
  vi.stubGlobal('localStorage', {
    getItem: vi.fn(() => null),
    setItem: vi.fn(),
    removeItem: vi.fn(),
  })

  return {
    list: vi.fn(),
		exportList: vi.fn(),
    getStats: vi.fn(),
    getSnapshotV2: vi.fn(),
    getById: vi.fn(),
    accountGetById: vi.fn(),
    getModelStats: vi.fn(),
    listErrorLogs: vi.fn(),
    getErrorLogsSummary: vi.fn(),
    routerReplace: vi.fn(),
		aoaToSheet: vi.fn(() => ({})),
		sheetAddAoa: vi.fn(),
		saveAs: vi.fn(),
		xlsxWrite: vi.fn(() => new Uint8Array([1, 2, 3])),
    showError: vi.fn(),
  }
})

const routeQuery = reactive<Record<string, string>>({})

const messages: Record<string, string> = {
  'admin.dashboard.timeRange': 'Time Range',
  'admin.dashboard.day': 'Day',
  'admin.dashboard.hour': 'Hour',
  'admin.usage.failedToLoadUser': 'Failed to load user',
	'admin.usage.requestId': 'Request ID',
	'usage.requestedModel': 'Requested model',
	'usage.sentUpstreamModel': 'Sent upstream model',
	'usage.upstreamResponseModel': 'Upstream response model',
	'usage.upstreamModelMismatch': 'Upstream model mismatch',
	'common.yes': 'Yes',
	'common.no': 'No',
}

const formatLocalDate = (date: Date): string => {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

vi.mock('@/api/admin', () => ({
  adminAPI: {
    usage: {
      list,
      getStats,
    },
    dashboard: {
      getSnapshotV2,
      getModelStats,
    },
    users: {
      getById,
    },
    accounts: {
      getById: accountGetById,
    },
  },
}))

vi.mock('@/api/admin/usage', () => ({
  adminUsageAPI: {
		list: exportList,
  },
}))

vi.mock('file-saver', () => ({ saveAs }))

vi.mock('xlsx', () => ({
	utils: {
		aoa_to_sheet: aoaToSheet,
		sheet_add_aoa: sheetAddAoa,
		book_new: vi.fn(() => ({})),
		book_append_sheet: vi.fn(),
	},
	write: xlsxWrite,
}))

vi.mock('@/api/admin/ops', () => ({
  listErrorLogs,
  getErrorLogsSummary,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError,
    showWarning: vi.fn(),
    showSuccess: vi.fn(),
    showInfo: vi.fn(),
  }),
}))

vi.mock('@/utils/format', () => ({
  formatReasoningEffort: (value: string | null | undefined) => value ?? '-',
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => messages[key] ?? key,
    }),
  }
})

vi.mock('vue-router', () => ({
  useRoute: () => ({
    get query() {
      return routeQuery
    },
  }),
  useRouter: () => ({
    replace: routerReplace,
  }),
}))

const AppLayoutStub = { template: '<div><slot /></div>' }
const UsageFiltersStub = defineComponent({
  props: {
    modelOptions: {
      type: Array as () => string[],
      default: () => [],
    },
  },
  emits: ['change', 'reset'],
  setup(_, { expose }) {
    const userKeyword = ref('')
    const apiKeyKeyword = ref('')
    const accountKeyword = ref('')
    let userSearchRevision = 0
    const setUserKeyword = (email: string) => {
      userSearchRevision += 1
      userKeyword.value = email
    }
    const setApiKeyKeyword = (label: string) => {
      apiKeyKeyword.value = label
    }
    const setAccountKeyword = (label: string) => {
      accountKeyword.value = label
    }
    expose({
      getUserSearchRevision: () => userSearchRevision,
      setUserKeyword,
      setApiKeyKeyword,
      setAccountKeyword,
      simulateUserInput: setUserKeyword,
    })
    return { userKeyword, apiKeyKeyword, accountKeyword }
  },
  template: '<div><span data-test="user-filter-label">{{ userKeyword }}</span><span data-test="api-key-filter-label">{{ apiKeyKeyword }}</span><span data-test="account-filter-label">{{ accountKeyword }}</span><span data-test="model-options">{{ modelOptions.join(",") }}</span><button class="apply-filters" @click="$emit(\'change\')">apply</button><button class="reset-filters" @click="$emit(\'reset\')">reset</button><slot name="after-reset" /></div>',
})
const UsageTableStub = {
  props: ['columns', 'highlightRowId', 'summary'],
  emits: ['userClick', 'accountClick'],
  template: '<div data-test="usage-table" :data-highlight-row-id="highlightRowId ?? \'\'" :data-summary-total-tokens="summary?.total_tokens ?? \'\'"><button class="user-click" @click="$emit(\'userClick\', 2)">user</button><button class="account-click" @click="$emit(\'accountClick\', 7, \'acc-seven\')">account</button></div>',
}
const UserTokenRankingStub = {
  emits: ['select-user'],
  template: '<div data-test="ranking"><button class="pick-user" @click="$emit(\'select-user\', 5, \'rank@test.com\')">pick</button></div>',
}
const ErrorKindSummaryStub = defineComponent({
  props: ['selectedKind', 'summary', 'loading', 'error'],
  emits: ['select', 'retry'],
  template: '<div data-test="error-kind-summary-stub" :data-error="error"><button class="pick-error-kind" @click="$emit(\'select\', \'routing|503|model_rate_limited\')">pick</button></div>',
})
const ModelDistributionChartStub = {
  props: ['metric'],
  emits: ['update:metric'],
  template: `
    <div data-test="model-chart">
      <span class="metric">{{ metric }}</span>
      <button class="switch-metric" @click="$emit('update:metric', 'actual_cost')">switch</button>
    </div>
  `,
}
const GroupDistributionChartStub = {
  props: ['metric'],
  emits: ['update:metric'],
  template: `
    <div data-test="group-chart">
      <span class="metric">{{ metric }}</span>
      <button class="switch-metric" @click="$emit('update:metric', 'actual_cost')">switch</button>
    </div>
  `,
}

const mountRouteFilteredUsageView = () => mount(UsageView, {
  global: { stubs: {
    AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
    UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
    Pagination: true, Select: true,
    DateRangePicker: true, Icon: true, TokenUsageTrend: true,
    ModelDistributionChart: true, GroupDistributionChart: true,
    EndpointDistributionChart: true, UserTokenRanking: true, APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true,
  } },
})

describe('admin UsageView route filters', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    Object.keys(routeQuery).forEach((key) => delete routeQuery[key])
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0,
      total_input_tokens: 0,
      total_output_tokens: 0,
      total_cache_tokens: 0,
      total_tokens: 0,
      total_cost: 0,
      total_actual_cost: 0,
      average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
    getById.mockReset()
    accountGetById.mockReset()
  })

  afterEach(() => {
    Object.keys(routeQuery).forEach((key) => delete routeQuery[key])
    vi.useRealTimers()
  })

  it('applies a routed account_id to usage requests and shows the account name', async () => {
    routeQuery.account_id = '7'
    accountGetById.mockResolvedValue({ id: 7, name: 'acc-seven' })

    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()

    expect(accountGetById).toHaveBeenCalledWith(7)
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ account_id: 7 }), expect.anything())
    expect(wrapper.find('[data-test="account-filter-label"]').text()).toBe('acc-seven')
  })

  it('shows the routed account ID when its name lookup fails', async () => {
    routeQuery.account_id = '7'
    accountGetById.mockRejectedValue(new Error('lookup failed'))

    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()

    expect(list).toHaveBeenCalledWith(expect.objectContaining({ account_id: 7 }), expect.anything())
    expect(wrapper.find('[data-test="account-filter-label"]').text()).toBe('#7')
  })

  it('ignores a non-numeric account_id in the route', async () => {
    routeQuery.account_id = 'abc'

    mountRouteFilteredUsageView()
    await flushPromises()

    expect(accountGetById).not.toHaveBeenCalled()
    expect(list).toHaveBeenCalled()
    expect(list.mock.calls[0][0].account_id).toBeUndefined()
  })

  it('shows the routed user while applying user_id to usage requests', async () => {
    routeQuery.user_id = '42'
    getById.mockResolvedValue({ id: 42, email: 'route-user@test.com' })

    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()

    expect(getById).toHaveBeenCalledWith(42, true)
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ user_id: 42 }), expect.anything())
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('route-user@test.com')
  })

  it('does not apply a stale routed user label after user_id changes', async () => {
    routeQuery.user_id = '42'
    let resolveLookup!: (user: { id: number; email: string }) => void
    getById.mockReturnValue(new Promise((resolve) => { resolveLookup = resolve }))

    const wrapper = mountRouteFilteredUsageView()
    await wrapper.vm.$nextTick()
    ;(wrapper.vm as any).filters.user_id = 84
    ;(wrapper.findComponent(UsageFiltersStub).vm as any).setUserKeyword('current-user@test.com')

    resolveLookup({ id: 42, email: 'stale-user@test.com' })
    await flushPromises()

    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('current-user@test.com')
  })

  it('does not overwrite newer user input when the routed user lookup succeeds', async () => {
    routeQuery.user_id = '42'
    let resolveLookup!: (user: { id: number; email: string }) => void
    getById.mockReturnValue(new Promise((resolve) => { resolveLookup = resolve }))

    const wrapper = mountRouteFilteredUsageView()
    await wrapper.vm.$nextTick()
    ;(wrapper.findComponent(UsageFiltersStub).vm as any).simulateUserInput('new-search@test.com')

    resolveLookup({ id: 42, email: 'route-user@test.com' })
    await flushPromises()

    expect((wrapper.vm as any).filters.user_id).toBe(42)
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('new-search@test.com')
  })

  it('does not overwrite newer user input when the routed user lookup fails', async () => {
    routeQuery.user_id = '42'
    let rejectLookup!: (error: Error) => void
    getById.mockReturnValue(new Promise((_, reject) => { rejectLookup = reject }))

    const wrapper = mountRouteFilteredUsageView()
    await wrapper.vm.$nextTick()
    ;(wrapper.findComponent(UsageFiltersStub).vm as any).simulateUserInput('new-search@test.com')

    rejectLookup(new Error('lookup failed'))
    await flushPromises()

    expect((wrapper.vm as any).filters.user_id).toBe(42)
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('new-search@test.com')
  })

  it('shows the routed user ID when its label lookup fails', async () => {
    routeQuery.user_id = '42'
    getById.mockRejectedValue(new Error('lookup failed'))

    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()

    expect(list).toHaveBeenCalledWith(expect.objectContaining({ user_id: 42 }), expect.anything())
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('42')
  })
})

describe('admin UsageView distribution metric toggles', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getById.mockReset()
    getModelStats.mockReset()

    list.mockResolvedValue({
      items: [],
      total: 0,
      pages: 0,
    })
    getStats.mockResolvedValue({
      total_requests: 0,
      total_input_tokens: 0,
      total_output_tokens: 0,
      total_cache_tokens: 0,
      total_tokens: 0,
      total_cost: 0,
      total_actual_cost: 0,
      average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({
      trend: [],
      models: [],
      groups: [],
    })
    getModelStats.mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('keeps previous model stats visible during refresh until new data arrives', async () => {
    // 首次加载返回 A
    getModelStats.mockResolvedValueOnce({ models: [{ model: 'A', total_tokens: 10 }] })

    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        AuditLogModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: ModelDistributionChartStub, GroupDistributionChart: GroupDistributionChartStub,
        EndpointDistributionChart: true, UserTokenRanking: true, APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()
    expect((wrapper.vm as any).requestedModelStats).toEqual([{ model: 'A', total_tokens: 10 }])

    // 刷新:让第二次 getModelStats 处于 pending,断言旧数据 A 仍在(不被清空成 [])
    let resolveSecond: (v: any) => void = () => {}
    getModelStats.mockReturnValueOnce(new Promise((res) => { resolveSecond = res }))
    ;(wrapper.vm as any).refreshData()
    await flushPromises()
    expect((wrapper.vm as any).requestedModelStats).toEqual([{ model: 'A', total_tokens: 10 }])

    // 新数据到达后替换为 B
    resolveSecond({ models: [{ model: 'B', total_tokens: 20 }] })
    await flushPromises()
    expect((wrapper.vm as any).requestedModelStats).toEqual([{ model: 'B', total_tokens: 20 }])
  })

  it('keeps model and group metric toggles independent without refetching chart data', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: true,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: ModelDistributionChartStub,
          GroupDistributionChart: GroupDistributionChartStub,
          UserTokenRanking: true, APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true,
        },
      },
    })

    vi.advanceTimersByTime(120)
    await flushPromises()

    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    const now = new Date()
    const yesterday = new Date(now.getTime() - 24 * 60 * 60 * 1000)
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({
      start_date: formatLocalDate(yesterday),
      end_date: formatLocalDate(now),
      granularity: 'hour'
    }))

    const modelChart = wrapper.find('[data-test="model-chart"]')
    const groupChart = wrapper.find('[data-test="group-chart"]')

    expect(modelChart.find('.metric').text()).toBe('tokens')
    expect(groupChart.find('.metric').text()).toBe('tokens')

    await modelChart.find('.switch-metric').trigger('click')
    await flushPromises()

    expect(modelChart.find('.metric').text()).toBe('actual_cost')
    expect(groupChart.find('.metric').text()).toBe('tokens')
    expect(getSnapshotV2).toHaveBeenCalledTimes(1)

    await groupChart.find('.switch-metric').trigger('click')
    await flushPromises()

    expect(modelChart.find('.metric').text()).toBe('actual_cost')
    expect(groupChart.find('.metric').text()).toBe('actual_cost')
    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
  })
})

describe('admin UsageView request ID column visibility', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.mocked(localStorage.getItem).mockReset().mockReturnValue(null)
    vi.mocked(localStorage.setItem).mockReset()
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('keeps request ID hidden by default and allows enabling it from column settings', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true, APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true,
        },
      },
    })
    await wrapper.vm.$nextTick()

    const usageTable = wrapper.findComponent(UsageTableStub)
    expect(usageTable.props('columns')).toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'reasoning_effort' })]),
    )
    expect(usageTable.props('columns')).not.toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'request_id' })]),
    )

    await wrapper.get('button[title="admin.users.columnSettings"]').trigger('click')
    const requestIdToggle = wrapper.findAll('button').find((button) => button.text() === 'Request ID')
    expect(requestIdToggle).toBeDefined()
    await requestIdToggle!.trigger('click')

    expect(usageTable.props('columns')).toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'request_id', label: 'Request ID' })]),
    )
    expect(localStorage.setItem).toHaveBeenCalledWith(
      'usage-hidden-columns-version',
      'request-id-hidden-by-default',
    )
  })
})

describe('admin UsageView handleUserClick', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getById.mockReset()
    accountGetById.mockReset()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('opens user via include_deleted when clicking a usage row user', async () => {
    getById.mockResolvedValue({ id: 2, email: 'd@test.com', deleted_at: '2026-05-28T00:00:00Z' })

    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true, APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true,
        },
      },
    })

    vi.advanceTimersByTime(120)
    await flushPromises()

    await wrapper.find('[data-test="usage-table"] .user-click').trigger('click')
    await flushPromises()

    expect(getById).toHaveBeenCalledWith(2, true)
  })

  it('filters by account and echoes the account name when clicking a usage row account', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true, APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true,
        },
      },
    })

    vi.advanceTimersByTime(120)
    await flushPromises()
    list.mockClear()

    await wrapper.find('[data-test="usage-table"] .account-click').trigger('click')
    await flushPromises()

    expect((wrapper.vm as any).filters.account_id).toBe(7)
    expect(wrapper.find('[data-test="account-filter-label"]').text()).toBe('acc-seven')
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ account_id: 7 }), expect.anything())
    // 账号下钻不需要再查账号详情（名称已随行数据带回）
    expect(accountGetById).not.toHaveBeenCalled()
  })
})

describe('admin UsageView errors tab filter forwarding', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getModelStats.mockReset()
    listErrorLogs.mockReset()
    getErrorLogsSummary.mockReset()
    showError.mockReset()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockResolvedValue({ models: [] })
    listErrorLogs.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getErrorLogsSummary.mockResolvedValue({ total: 0, items: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('forwards model/account_id/group_id to listErrorLogs on the errors tab', async () => {
    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        AuditLogModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: true, APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true, OpsErrorLogTable: true, OpsErrorDetailModal: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()

    // 模拟用户在过滤器里选择了模型/账户/分组
    const vm = wrapper.vm as any
    vm.filters.model = 'gpt-5.3-codex'
    vm.filters.account_id = 7
    vm.filters.group_id = 3
    await flushPromises()

    // 切换到「错误请求」标签（第二个 tab 按钮）触发 loadAdminErrors
    const tabs = wrapper.findAll('[data-testid="usage-detail-tab"]')
    await tabs[1].trigger('click')
    await flushPromises()

    expect(listErrorLogs).toHaveBeenCalledWith(expect.objectContaining({
      view: 'all',
      model: 'gpt-5.3-codex',
      account_id: 7,
      group_id: 3,
    }), expect.anything())
  })

  it('sends the chosen request size floor to both the list and the summary', async () => {
    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        AuditLogModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: true, APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true, OpsErrorLogTable: true, OpsErrorDetailModal: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()

    const vm = wrapper.vm as any
    vm.filters.min_request_body_bytes = 2 * 1024 * 1024
    await flushPromises()
    await wrapper.findAll('[data-testid="usage-detail-tab"]')[1].trigger('click')
    await flushPromises()

    expect(listErrorLogs).toHaveBeenCalledWith(
      expect.objectContaining({ min_request_body_bytes: 2 * 1024 * 1024 }),
      expect.anything()
    )
    expect(getErrorLogsSummary).toHaveBeenCalledWith(
      expect.objectContaining({ min_request_body_bytes: 2 * 1024 * 1024 }),
      expect.anything()
    )
  })

  it('filters the list by selected kind without refetching the summary', async () => {
    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: true, APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true, OpsErrorLogTable: true, OpsErrorDetailModal: true,
        ErrorKindSummary: ErrorKindSummaryStub,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()

    await wrapper.findAll('[data-testid="usage-detail-tab"]')[1].trigger('click')
    await flushPromises()

    expect(getErrorLogsSummary).toHaveBeenCalledWith(
      expect.not.objectContaining({ error_kind: expect.anything() }),
      expect.anything()
    )

    listErrorLogs.mockClear()
    getErrorLogsSummary.mockClear()
    await wrapper.find('[data-test="error-kind-summary-stub"] .pick-error-kind').trigger('click')
    await flushPromises()

    expect(listErrorLogs).toHaveBeenCalledWith(
      expect.objectContaining({ error_kind: 'routing|503|model_rate_limited' }),
      expect.anything()
    )
    expect(getErrorLogsSummary).not.toHaveBeenCalled()
  })

  it('clears the selected error kind when filters are reapplied', async () => {
    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: true, APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true, OpsErrorLogTable: true, OpsErrorDetailModal: true,
        ErrorKindSummary: ErrorKindSummaryStub,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()

    await wrapper.findAll('[data-testid="usage-detail-tab"]')[1].trigger('click')
    await flushPromises()
    await wrapper.find('[data-test="error-kind-summary-stub"] .pick-error-kind').trigger('click')
    await flushPromises()

    expect(listErrorLogs.mock.calls.at(-1)?.[0]).toEqual(expect.objectContaining({
      error_kind: 'routing|503|model_rate_limited',
    }))

    listErrorLogs.mockClear()
    await wrapper.find('.apply-filters').trigger('click')
    await flushPromises()

    const nextListParams = listErrorLogs.mock.calls.at(-1)?.[0]
    expect(nextListParams.error_kind).toBeUndefined()
  })

  it('passes summary failures to the summary component without a global error toast', async () => {
    getErrorLogsSummary.mockRejectedValueOnce(new Error('summary failed'))
    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: true, APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true, OpsErrorLogTable: true, OpsErrorDetailModal: true,
        ErrorKindSummary: ErrorKindSummaryStub,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()

    await wrapper.findAll('[data-testid="usage-detail-tab"]')[1].trigger('click')
    await flushPromises()

    expect(showError).not.toHaveBeenCalled()
    expect(wrapper.findComponent(ErrorKindSummaryStub).props('error')).toBe(true)
  })
})

describe('admin UsageView ranking tab', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getModelStats.mockReset()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('mounts ranking lazily and drill-down sets user filter then jumps back to usage tab', async () => {
    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: UserTokenRankingStub, OpsErrorLogTable: true, OpsErrorDetailModal: true,
        APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()

    // 懒挂载:切到排行 tab 前不渲染
    expect(wrapper.find('[data-test="ranking"]').exists()).toBe(false)

    const tabs = wrapper.findAll('[data-testid="usage-detail-tab"]')
    expect(tabs).toHaveLength(4)
    await tabs[2].trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="ranking"]').exists()).toBe(true)

    // 下钻:设置 user_id、切回用量明细 tab 并按新筛选重新拉取列表
    list.mockClear()
    await wrapper.find('[data-test="ranking"] .pick-user').trigger('click')
    await flushPromises()

    expect((wrapper.vm as any).activeTab).toBe('usage')
    expect((wrapper.vm as any).filters.user_id).toBe(5)
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ user_id: 5 }), expect.anything())
  })
})

describe('admin UsageView model audit export', () => {
	beforeEach(() => {
		vi.useFakeTimers()
		list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
		exportList.mockReset().mockResolvedValue({
			items: [{
				id: 1,
				created_at: '2026-08-04T00:00:00Z',
				model: 'gpt-5.6-sol',
				upstream_model: 'gpt-5.5',
				upstream_response_model: 'gpt-5.4',
				upstream_model_mismatch: true,
				request_type: 'sync',
				input_tokens: 1,
				output_tokens: 1,
				cache_read_tokens: 0,
				cache_creation_tokens: 0,
				duration_ms: 10,
			}],
			total: 1,
			pages: 1,
		})
		getStats.mockReset().mockResolvedValue({
			total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
			total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
		})
		getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
		getModelStats.mockReset().mockResolvedValue({ models: [] })
		aoaToSheet.mockClear()
		sheetAddAoa.mockClear()
		saveAs.mockClear()
		xlsxWrite.mockClear()
	})

	afterEach(() => {
		vi.useRealTimers()
	})

	it('exports requested, sent, response, and mismatch as separate admin columns', async () => {
		const wrapper = mountRouteFilteredUsageView()
		vi.advanceTimersByTime(120)
		await flushPromises()

		await (wrapper.vm as any).exportToExcel()
		await flushPromises()

		const headers = aoaToSheet.mock.calls[0][0][0]
		expect(headers.slice(4, 8)).toEqual([
			'Requested model',
			'Sent upstream model',
			'Upstream response model',
			'Upstream model mismatch',
		])
		const row = sheetAddAoa.mock.calls[0][1][0]
		expect(row.slice(4, 8)).toEqual(['gpt-5.6-sol', 'gpt-5.5', 'gpt-5.4', 'Yes'])
		expect(saveAs).toHaveBeenCalledTimes(1)
	})
})

describe('admin UsageView routing visibility', () => {
  const OpsErrorLogTableStub = defineComponent({
    name: 'OpsErrorLogTableStub',
    props: ['visibleColumnKeys', 'inlineDiagnosis', 'rows'],
    emits: ['openErrorDetail'],
    template: '<div data-test="ops-error-table" />',
  })
  const stubs = () => ({
    AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
    UsageTable: UsageTableStub, UsageExportProgress: true, UsageCleanupDialog: true,
    AuditLogModal: true, Pagination: true, Select: true,
    DateRangePicker: true, Icon: true, TokenUsageTrend: true,
    ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
    UserTokenRanking: true, APIKeyTokenRanking: true, RankingTrendCard: true, RankingShareCard: true, ErrorKindSummary: true, OpsErrorLogTable: OpsErrorLogTableStub,
  })

  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
    listErrorLogs.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getErrorLogsSummary.mockReset().mockResolvedValue({ total: 0, items: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('passes the chosen routing method to the usage list and resets it with 全部', async () => {
    const wrapper = mount(UsageView, { global: { stubs: stubs() } })
    await flushPromises()
    list.mockClear()

    const chips = wrapper.findAll('[data-test="routing-method-chip"]')
    expect(chips.map((c) => c.attributes('data-value'))).toEqual(['', 'load_balance', 'sticky', 'switched', 'queued'])

    for (const value of ['load_balance', 'sticky', 'switched', 'queued']) {
      await wrapper.get(`[data-test="routing-method-chip"][data-value="${value}"]`).trigger('click')
      await flushPromises()
      expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ routing_method: value, page: 1 }), expect.anything())
    }
    expect(wrapper.get('[data-test="routing-method-chip"][data-value="queued"]').attributes('aria-pressed')).toBe('true')

    await wrapper.get('[data-test="routing-method-chip"][data-value=""]').trigger('click')
    await flushPromises()
    expect(list.mock.calls.at(-1)![0].routing_method).toBeUndefined()
  })

  it('includes the routing column in usage column settings', async () => {
    const wrapper = mount(UsageView, { global: { stubs: stubs() } })
    await flushPromises()
    const usageTable = wrapper.findComponent(UsageTableStub)
    expect(usageTable.props('columns')).toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'routing', label: 'admin.routing.column' })]),
    )

    await wrapper.get('button[title="admin.users.columnSettings"]').trigger('click')
    const toggle = wrapper.findAll('button').find((b) => b.text() === 'admin.routing.column')
    expect(toggle).toBeDefined()
    await toggle!.trigger('click')
    expect(usageTable.props('columns')).not.toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'routing' })]),
    )
  })

  it('renders the errors tab inline with reason/candidates columns and no detail modal', async () => {
    const wrapper = mount(UsageView, { global: { stubs: stubs() } })
    await flushPromises()
    await wrapper.findAll('[data-testid="usage-detail-tab"]')[1].trigger('click')
    await flushPromises()

    const table = wrapper.findComponent(OpsErrorLogTableStub)
    expect(table.props('inlineDiagnosis')).not.toBe(false)
    expect(table.props('inlineDiagnosis')).not.toBeUndefined()
    expect(table.props('visibleColumnKeys')).toEqual(expect.arrayContaining(['reason', 'candidates', 'actions']))
    expect(wrapper.findComponent({ name: 'OpsErrorDetailModal' }).exists()).toBe(false)

    await wrapper.get('button[title="admin.users.columnSettings"]').trigger('click')
    const labels = wrapper.findAll('button').map((b) => b.text())
    expect(labels).toEqual(expect.arrayContaining(['admin.routing.errorColumns.reason', 'admin.routing.errorColumns.candidates']))
  })
})

describe('admin UsageView exact request deep-link & tab query', () => {
  const stubs = () => ({
    AppLayout: AppLayoutStub,
    UsageStatsCards: true,
    DateRangePicker: true,
    Select: true,
    ModelDistributionChart: true,
    GroupDistributionChart: true,
    EndpointDistributionChart: true,
    TokenUsageTrend: true,
    UsageFilters: UsageFiltersStub,
    UsageTable: UsageTableStub,
    Pagination: true,
    UsageExportProgress: true,
    UsageCleanupDialog: true,
    ErrorKindSummary: ErrorKindSummaryStub,
    OpsErrorLogTable: true,
    UserTokenRanking: UserTokenRankingStub,
    APIKeyTokenRanking: true,
    RankingTrendCard: true,
    RankingShareCard: true,
    Icon: true,
  })

  beforeEach(() => {
    vi.useFakeTimers()
    Object.keys(routeQuery).forEach((k) => delete routeQuery[k])
    routerReplace.mockReset().mockImplementation(({ query }: { query?: Record<string, string> }) => {
      Object.keys(routeQuery).forEach((k) => delete routeQuery[k])
      if (query) {
        Object.assign(routeQuery, query)
      }
      return Promise.resolve()
    })
    list.mockReset().mockResolvedValue({ items: [], total: 0 })
    getStats.mockReset().mockResolvedValue({ total_requests: 0 })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
    accountGetById.mockReset().mockResolvedValue({ id: 2, name: 'acc-two' })
    listErrorLogs.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getErrorLogsSummary.mockReset().mockResolvedValue({ total: 0, items: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('pins to exact usage_log_id/request_id from route query, echoes model option, and clears pin & URL query without duplicate fetch', async () => {
    routeQuery.account_id = '2'
    routeQuery.usage_log_id = '4854'
    routeQuery.request_id = 'req-1'
    routeQuery.model = 'grok-3-mini'
    routeQuery.start_date = '2026-09-07'
    routeQuery.end_date = '2026-09-07'

    const wrapper = mount(UsageView, { global: { stubs: stubs() } })
    await flushPromises()

    expect(list).toHaveBeenCalledWith(
      expect.objectContaining({
        account_id: 2,
        usage_log_id: 4854,
        request_id: 'req-1',
        model: 'grok-3-mini',
        start_date: '2026-09-07',
        end_date: '2026-09-07',
      }),
      expect.anything(),
    )

    // 无模型统计数据时，modelNameOptions 保底包含深链传入的 model
    expect(wrapper.get('[data-test="model-options"]').text()).toContain('grok-3-mini')

    const banner = wrapper.get('[data-testid="exact-request-pin-banner"]')
    expect(banner.exists()).toBe(true)
    expect(wrapper.get('[data-test="usage-table"]').attributes('data-highlight-row-id')).toBe('4854')

    list.mockClear()
    await wrapper.get('[data-testid="clear-exact-request-pin"]').trigger('click')
    await flushPromises()

    // 同步通过 router.replace 清理 URL query 中的 usage_log_id/request_id，保留其它筛选
    expect(routerReplace).toHaveBeenCalledWith({
      query: {
        account_id: '2',
        model: 'grok-3-mini',
        start_date: '2026-09-07',
        end_date: '2026-09-07',
      },
    })
    // router.replace 改写 route.query 后不应触发重复加载
    expect(list).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="exact-request-pin-banner"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="usage-table"]').attributes('data-highlight-row-id')).toBe('')
    const lastCallParams = list.mock.calls.at(-1)![0]
    expect(lastCallParams.usage_log_id).toBeUndefined()
    expect(lastCallParams.request_id).toBeUndefined()
    expect(lastCallParams.account_id).toBe(2)
    expect(lastCallParams.start_date).toBe('2026-09-07')
    expect(lastCallParams.end_date).toBe('2026-09-07')
  })

  it('reacts to in-page route.query changes, switches back to usage tab, and clears stale filter labels', async () => {
    routeQuery.tab = 'errors'
    routeQuery.account_id = '2'
    routeQuery.start_date = '2026-09-07'
    routeQuery.end_date = '2026-09-07'
    accountGetById.mockImplementation((id: number) => Promise.resolve({ id, name: `acc-${id}` }))

    const wrapper = mount(UsageView, { global: { stubs: stubs() } })
    await flushPromises()
    expect(wrapper.get('[data-test="account-filter-label"]').text()).toBe('acc-2')

    // 二次变更 query：切到新账号的精准请求且不带 tab，应自动切回 usage tab 并更新回显
    list.mockClear()
    delete routeQuery.tab
    routeQuery.account_id = '9'
    routeQuery.usage_log_id = '777'
    routeQuery.request_id = 'req-777'
    await flushPromises()

    expect(list).toHaveBeenCalledTimes(1)
    expect(list).toHaveBeenLastCalledWith(
      expect.objectContaining({
        account_id: 9,
        usage_log_id: 777,
        request_id: 'req-777',
      }),
      expect.anything(),
    )
    expect(wrapper.get('[data-test="account-filter-label"]').text()).toBe('acc-9')
    expect(wrapper.get('[data-testid="exact-request-pin-banner"]').exists()).toBe(true)

    // 再次变更 query：清空 account_id 与锁定参数，仅按 model 筛选，旧账号回显应被清空
    list.mockClear()
    delete routeQuery.account_id
    delete routeQuery.usage_log_id
    delete routeQuery.request_id
    routeQuery.model = 'claude-sonnet-4'
    await flushPromises()

    expect(list).toHaveBeenCalledTimes(1)
    expect(list).toHaveBeenLastCalledWith(
      expect.objectContaining({
        account_id: undefined,
        usage_log_id: undefined,
        request_id: undefined,
        model: 'claude-sonnet-4',
      }),
      expect.anything(),
    )
    expect(wrapper.get('[data-test="account-filter-label"]').text()).toBe('')
    expect(wrapper.find('[data-testid="exact-request-pin-banner"]').exists()).toBe(false)
  })

  it('clears route filter queries when resetFilters is triggered', async () => {
    routeQuery.account_id = '2'
    routeQuery.usage_log_id = '4854'
    routeQuery.model = 'grok-3-mini'

    const wrapper = mount(UsageView, { global: { stubs: stubs() } })
    await flushPromises()

    list.mockClear()
    await wrapper.get('button.reset-filters').trigger('click')
    await flushPromises()

    expect(routerReplace).toHaveBeenCalledWith({ query: {} })
    expect(list).toHaveBeenCalledTimes(1)
  })

  it('opens errors tab directly and loads account error logs when tab=errors is in query', async () => {
    routeQuery.tab = 'errors'
    routeQuery.account_id = '2'
    routeQuery.start_date = '2026-09-07'
    routeQuery.end_date = '2026-09-07'

    mount(UsageView, { global: { stubs: stubs() } })
    await flushPromises()

    expect(listErrorLogs).toHaveBeenCalledWith(
      expect.objectContaining({ account_id: 2 }),
      expect.anything(),
    )
    expect(getErrorLogsSummary).toHaveBeenCalledWith(
      expect.objectContaining({ account_id: 2 }),
      expect.anything(),
    )
  })

  it('passes usageStats summary to UsageTable', async () => {
    getStats.mockResolvedValue({
      total_requests: 15,
      total_input_tokens: 10000,
      total_output_tokens: 2500,
      total_cache_tokens: 3000,
      total_cache_creation_tokens: 1000,
      total_cache_read_tokens: 2000,
      total_tokens: 15500,
      total_cost: 1.2,
      total_actual_cost: 1.5,
      total_account_cost: 0.9,
      average_duration_ms: 800,
    })

    const wrapper = mount(UsageView, { global: { stubs: stubs() } })
    await flushPromises()

    expect(wrapper.get('[data-test="usage-table"]').attributes('data-summary-total-tokens')).toBe('15500')
  })
})
