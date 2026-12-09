<template>
  <article
    data-test="period-item"
    :data-status="record.status"
    :class="[
      'overflow-hidden rounded-2xl bg-white shadow-sm ring-1 transition-shadow dark:bg-dark-800',
      isActive ? 'ring-primary-300 dark:ring-primary-700' : 'ring-gray-900/5 dark:ring-dark-700',
      expanded ? 'shadow-md' : 'hover:shadow-md'
    ]"
  >
    <button
      type="button"
      data-test="period-toggle"
      class="flex w-full items-start gap-3 p-4 text-left sm:items-center"
      :aria-expanded="expanded"
      :aria-controls="panelId"
      @click="emit('toggle')"
    >
      <Icon
        name="chevronRight"
        size="sm"
        :class="['mt-0.5 shrink-0 text-gray-400 transition-transform duration-200 sm:mt-0', { 'rotate-90': expanded }]"
      />
      <span class="grid min-w-0 flex-1 grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-[minmax(0,2.2fr)_repeat(4,minmax(0,1fr))]">
        <span class="col-span-2 block min-w-0 sm:col-span-1">
          <span class="flex flex-wrap items-center gap-1.5">
            <span data-test="period-status" :class="['badge', isActive ? 'badge-primary' : 'badge-gray']">
              {{ isActive ? t('admin.accounts.quotaWindowHistory.periods.active') : t('admin.accounts.quotaWindowHistory.periods.settled') }}
            </span>
            <span v-if="record.pause_triggered" data-test="period-paused" class="badge badge-danger">
              {{ t('admin.accounts.quotaWindowHistory.periods.pauseTriggered') }}
            </span>
          </span>
          <span class="mt-1 block truncate text-xs text-gray-600 dark:text-gray-300" data-test="period-range">
            {{ formatDateTimeToMinute(record.window_start) }} → {{ formatDateTimeToMinute(record.window_end) }}
          </span>
        </span>
        <QuotaWindowMetric :label="t('admin.accounts.quotaWindowHistory.periods.peak')">
          <span data-test="period-peak">{{ formatUtilization(record.peak_utilization) }}</span>
          <span class="ml-1 text-[11px] font-normal text-gray-400">
            {{ t('admin.accounts.quotaWindowHistory.periods.last') }} {{ formatUtilization(record.last_utilization) }}
          </span>
          <template #extra>
            <span class="mt-1 block h-1 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-600">
              <span :class="['block h-full rounded-full', utilizationBarClass]" :style="{ width: `${clampedPeak}%` }"></span>
            </span>
          </template>
        </QuotaWindowMetric>
        <QuotaWindowMetric :label="t('admin.accounts.quotaWindowHistory.periods.requests')">
          {{ formatNumberLocaleString(record.total_requests) }}
        </QuotaWindowMetric>
        <QuotaWindowMetric :label="t('admin.accounts.quotaWindowHistory.periods.tokens')">
          {{ formatCompactNumber(record.total_tokens) }}
        </QuotaWindowMetric>
        <QuotaWindowMetric :label="t('admin.accounts.quotaWindowHistory.periods.fullTokens')">
          <span data-test="period-full-tokens" :class="fullTokens === null ? 'font-normal text-gray-400' : 'text-primary-700 dark:text-primary-300'">
            {{ fullTokens === null ? t('admin.accounts.quotaWindowHistory.periods.notEstimated') : formatCompactNumber(Math.round(fullTokens)) }}
          </span>
        </QuotaWindowMetric>
      </span>
    </button>

    <div
      v-if="expanded"
      :id="panelId"
      data-test="period-detail"
      class="space-y-3 border-t border-gray-100 px-4 pb-4 pt-3 dark:border-dark-700"
    >
      <div class="flex flex-wrap items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
        <span>
          {{ t('admin.accounts.quotaWindowHistory.periods.costSummary', { cost: formatCurrency(record.total_cost), userCost: formatCurrency(record.total_user_cost) }) }}
          <template v-if="fullCost !== null">
            · {{ t('admin.accounts.quotaWindowHistory.periods.fullCost', { cost: formatCurrency(fullCost) }) }}
          </template>
        </span>
        <RouterLink
          data-test="period-usage-link"
          :to="{ path: '/admin/usage', query: usageQuery }"
          class="inline-flex items-center gap-1 font-medium text-primary-600 hover:underline dark:text-primary-400"
        >
          <Icon name="externalLink" size="xs" />
          {{ t('admin.accounts.quotaWindowHistory.periods.viewUsage') }}
        </RouterLink>
      </div>
      <QuotaWindowModelTable :breakdown="record.model_breakdown ?? []" />
    </div>
  </article>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import Icon from '@/components/icons/Icon.vue'
import type { QuotaWindowHistoryRecord } from '@/types'
import {
  formatCompactNumber,
  formatCurrency,
  formatDateTimeToMinute,
  formatNumberLocaleString
} from '@/utils/format'
import {
  buildUsageQuery,
  formatUtilization,
  periodKey,
  resolveFullEquivalentCost,
  resolveFullEquivalentTokens
} from '../quotaWindowHistory'
import QuotaWindowMetric from './QuotaWindowMetric.vue'
import QuotaWindowModelTable from './QuotaWindowModelTable.vue'

const props = defineProps<{
  record: QuotaWindowHistoryRecord
  accountId: number
  expanded: boolean
}>()

const emit = defineEmits<{ toggle: [] }>()

const { t } = useI18n()

const isActive = computed(() => props.record.status === 'active')
const panelId = computed(() => `quota-period-${periodKey(props.record).replace(/[^a-zA-Z0-9-]/g, '-')}`)
const fullTokens = computed(() => resolveFullEquivalentTokens(props.record))
const fullCost = computed(() => resolveFullEquivalentCost(props.record))
const usageQuery = computed(() => buildUsageQuery(props.accountId, props.record))
const clampedPeak = computed(() => Math.min(100, Math.max(0, props.record.peak_utilization)))
const utilizationBarClass = computed(() => {
  const peak = props.record.peak_utilization
  if (peak >= 95) return 'bg-red-500'
  if (peak >= 80) return 'bg-amber-500'
  return 'bg-primary-500'
})
</script>
