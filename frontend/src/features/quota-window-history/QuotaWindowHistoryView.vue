<template>
  <AppLayout>
    <div class="w-full min-w-0 space-y-5 pb-8">
      <QuotaWindowViewSwitch current="accounts" />
      <QuotaWindowToolbar
        :accounts="accountOptions"
        :account-id="accountId"
        :window-type="windowType"
        :disabled-windows="disabledWindows"
        :loading="loading"
        :accounts-load-failed="accountsLoadFailed"
        @update:account-id="switchAccount"
        @update:window-type="switchWindow"
        @refresh="refresh"
        @back="router.push('/admin/accounts')"
      />

      <section v-if="noAccounts" data-test="no-accounts-state" :class="stateCardClass">
        <p class="text-sm font-medium text-gray-700 dark:text-gray-200">{{ t('admin.accounts.quotaWindowHistory.noAccounts.title') }}</p>
        <p class="mx-auto mt-1 max-w-md text-xs leading-5 text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.quotaWindowHistory.noAccounts.description') }}
        </p>
      </section>
      <section v-else-if="accountId <= 0 || (loading && !history)" data-test="loading-state" :class="stateCardClass">
        <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.accounts.quotaWindowHistory.loading') }}</p>
      </section>
      <section v-else-if="loadError" data-test="error-state" :class="stateCardClass">
        <p class="text-sm font-medium text-red-600 dark:text-red-400">{{ t('admin.accounts.quotaWindowHistory.loadError') }}</p>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ loadError }}</p>
        <button type="button" data-test="retry-button" class="btn btn-secondary btn-sm mt-4" @click="loadHistory">
          {{ t('admin.accounts.quotaWindowHistory.retry') }}
        </button>
      </section>
      <section v-else-if="history && !history.supported" data-test="unsupported-state" :class="stateCardClass">
        <Icon name="infoCircle" size="lg" class="mx-auto text-gray-300 dark:text-gray-600" />
        <p class="mt-3 text-sm font-medium text-gray-700 dark:text-gray-200">
          {{ t('admin.accounts.quotaWindowHistory.unsupported.title', { name: history.account_name }) }}
        </p>
        <p class="mx-auto mt-1 max-w-md text-xs leading-5 text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.quotaWindowHistory.unsupported.description', { type: `${history.platform}/${history.account_type}` }) }}
        </p>
      </section>
      <section v-else-if="items.length === 0" data-test="empty-state" :class="stateCardClass">
        <p class="text-sm font-medium text-gray-700 dark:text-gray-200">{{ t('admin.accounts.quotaWindowHistory.empty.title') }}</p>
        <p class="mx-auto mt-1 max-w-md text-xs leading-5 text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.quotaWindowHistory.empty.description') }}
        </p>
      </section>
      <template v-else>
        <QuotaWindowTrendChart :points="trendPoints" :window-type="windowType" />
        <section class="space-y-3" data-test="period-list">
          <div class="flex flex-wrap items-baseline justify-between gap-2 px-1">
            <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
              {{ t('admin.accounts.quotaWindowHistory.periods.title') }}
            </h2>
            <span class="text-[11px] text-gray-400 dark:text-gray-500">
              {{ t('admin.accounts.quotaWindowHistory.periods.count', { count: items.length }) }}
            </span>
          </div>
          <QuotaWindowPeriodItem
            v-for="record in items"
            :key="periodKey(record)"
            :record="record"
            :account-id="accountId"
            :expanded="expandedKeys.has(periodKey(record))"
            @toggle="toggle(periodKey(record))"
          />
        </section>
      </template>
      <QuotaWindowCooldownPanel v-if="account || accountLoadFailed" :account="account" :load-failed="accountLoadFailed" />
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
/* ==========================================================================
 * 5h / 7d 周期明细页：/admin/quota-windows?account=<id>&window=5h|7d
 * --------------------------------------------------------------------------
 * 路由即状态 —— 账号与窗口切换只改 URL，数据加载统一由 watch 驱动：
 *   无 ?account     → 账号列表就绪后 replace 成第一个账号
 *   账号无 5h 限额   → 探测后 replace 成 window=7d，5h 按钮置灰
 * ========================================================================== */
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'

import { adminAPI } from '@/api/admin'
import Icon from '@/components/icons/Icon.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import type { Account, QuotaWindowHistoryResponse, QuotaWindowType } from '@/types'
import QuotaWindowCooldownPanel from './components/QuotaWindowCooldownPanel.vue'
import QuotaWindowPeriodItem from './components/QuotaWindowPeriodItem.vue'
import QuotaWindowToolbar from './components/QuotaWindowToolbar.vue'
import QuotaWindowTrendChart from './components/QuotaWindowTrendChart.vue'
import QuotaWindowViewSwitch from './components/QuotaWindowViewSwitch.vue'
import {
  QUOTA_WINDOW_HISTORY_LIMIT,
  QUOTA_WINDOW_PROBE_LIMIT,
  buildAccountOptions,
  buildTrendPoints,
  lacksFiveHourWindow,
  normalizeQuotaWindowType,
  parseQuotaWindowAccountId,
  periodKey,
  preferQuotaWindow,
  quotaWindowRoute
} from './quotaWindowHistory'

const ACCOUNT_LIST_PAGE_SIZE = 1000
const stateCardClass =
  'rounded-2xl bg-white p-10 text-center shadow-sm ring-1 ring-gray-900/5 dark:bg-dark-800 dark:ring-dark-700'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const accountId = computed(() => parseQuotaWindowAccountId(route.query.account))
const windowType = computed(() => normalizeQuotaWindowType(route.query.window))

const history = ref<QuotaWindowHistoryResponse | null>(null)
const loading = ref(false)
const loadError = ref<string | null>(null)
const accounts = ref<Account[]>([])
const accountsReady = ref(false)
const accountsLoadFailed = ref(false)
const expandedKeys = ref(new Set<string>())
const account = ref<Account | null>(null)
const accountLoadFailed = ref(false)
/** 按账号缓存的「无 5h 限额」探测结果；刷新时清空重测 */
const lacks5hByAccount = ref(new Map<number, boolean>())
let requestSeq = 0
let accountSeq = 0

const items = computed(() => history.value?.items ?? [])
const trendPoints = computed(() => buildTrendPoints(items.value))
const accountOptions = computed(() => {
  const current = history.value
  const fallback = current
    ? { id: current.account_id, name: current.account_name, platform: current.platform, type: current.account_type }
    : null
  return buildAccountOptions(accounts.value, fallback)
})
const noAccounts = computed(() => accountId.value <= 0 && accountsReady.value && accountOptions.value.length === 0)
const disabledWindows = computed<QuotaWindowType[]>(() =>
  lacks5hByAccount.value.get(accountId.value) ? ['5h'] : []
)

/** 不带 window_type 取最新若干期判断窗口可用性；探测失败不干预用户选择 */
async function probeLacks5h(id: number): Promise<boolean> {
  const cached = lacks5hByAccount.value.get(id)
  if (cached !== undefined) return cached
  try {
    const sample = await adminAPI.accounts.getQuotaWindowHistory(id, { limit: QUOTA_WINDOW_PROBE_LIMIT })
    const lacks5h = lacksFiveHourWindow(sample.items)
    lacks5hByAccount.value = new Map(lacks5hByAccount.value).set(id, lacks5h)
    return lacks5h
  } catch {
    return false
  }
}

function applyHistory(result: QuotaWindowHistoryResponse): void {
  history.value = result
  const first = result.items[0]
  expandedKeys.value = new Set(first ? [periodKey(first)] : [])
}

async function loadHistory(): Promise<void> {
  const id = accountId.value
  if (id <= 0) return
  const seq = ++requestSeq
  if (history.value?.account_id !== id) history.value = null
  loading.value = true
  loadError.value = null
  try {
    const target = preferQuotaWindow(windowType.value, await probeLacks5h(id))
    if (seq !== requestSeq) return
    // 保持 loading：URL 改成 7d 后由 watch 触发的下一轮加载接管，避免闪一下空态
    if (target !== windowType.value) {
      void router.replace(quotaWindowRoute(id, target))
      return
    }
    const result = await adminAPI.accounts.getQuotaWindowHistory(id, {
      window_type: target,
      limit: QUOTA_WINDOW_HISTORY_LIMIT
    })
    if (seq !== requestSeq) return
    applyHistory(result)
    loading.value = false
  } catch (error) {
    if (seq !== requestSeq) return
    loadError.value = error instanceof Error ? error.message : String(error)
    loading.value = false
  }
}

/** 下拉选项：只列 OpenAI OAuth（周期历史目前只有它们有数据），失败只降级为仅显示当前账号 */
async function loadAccounts(): Promise<void> {
  try {
    const page = await adminAPI.accounts.list(1, ACCOUNT_LIST_PAGE_SIZE, {
      platform: 'openai',
      type: 'oauth',
      lite: '1'
    })
    accounts.value = page?.items ?? []
  } catch {
    accountsLoadFailed.value = true
  } finally {
    accountsReady.value = true
  }
}

/** 「限流情况」需要 extra.model_rate_limits：单独拉当前账号，失败只影响该区块 */
async function loadAccount(): Promise<void> {
  if (accountId.value <= 0) return
  const seq = ++accountSeq
  if (account.value?.id !== accountId.value) account.value = null
  accountLoadFailed.value = false
  try {
    const result = await adminAPI.accounts.getById(accountId.value)
    if (seq === accountSeq) account.value = result
  } catch {
    if (seq === accountSeq) accountLoadFailed.value = true
  }
}

/** URL 未指定账号时默认选中下拉第一个（replace，不污染返回栈） */
function selectDefaultAccount(): void {
  const first = accountOptions.value[0]
  if (accountId.value <= 0 && first) void router.replace(quotaWindowRoute(first.id, windowType.value))
}

function refresh(): void {
  lacks5hByAccount.value = new Map()
  void loadHistory()
  void loadAccount()
}

function switchAccount(id: number): void {
  if (id !== accountId.value) void router.push(quotaWindowRoute(id, windowType.value))
}

function switchWindow(type: QuotaWindowType): void {
  if (type !== windowType.value) void router.replace(quotaWindowRoute(accountId.value, type))
}

function toggle(key: string): void {
  const next = new Set(expandedKeys.value)
  if (!next.delete(key)) next.add(key)
  expandedKeys.value = next
}

watch([accountId, windowType], () => void loadHistory())
watch(accountId, () => void loadAccount())
watch([accountId, accountOptions], selectDefaultAccount)
onMounted(() => {
  refresh()
  void loadAccounts()
})
</script>
