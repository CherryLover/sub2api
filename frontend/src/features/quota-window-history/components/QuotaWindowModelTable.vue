<template>
  <p
    v-if="rows.length === 0"
    data-test="model-table-empty"
    class="rounded-xl bg-gray-50 px-3 py-4 text-center text-xs text-gray-500 dark:bg-dark-700/50 dark:text-gray-400"
  >
    {{ t('admin.accounts.quotaWindowHistory.models.empty') }}
  </p>
  <div v-else class="-mx-1 overflow-x-auto px-1">
    <table data-test="model-table" class="w-full min-w-[760px] text-xs">
      <thead>
        <tr class="border-b border-gray-200 text-left text-[11px] uppercase tracking-wide text-gray-500 dark:border-dark-600 dark:text-gray-400">
          <th scope="col" class="py-2 pr-3 font-medium">{{ t('admin.accounts.quotaWindowHistory.models.model') }}</th>
          <th scope="col" class="px-2 py-2 text-right font-medium">{{ t('admin.accounts.quotaWindowHistory.models.requests') }}</th>
          <th scope="col" class="px-2 py-2 font-medium">{{ t('admin.accounts.quotaWindowHistory.models.share') }}</th>
          <th scope="col" class="px-2 py-2 text-right font-medium">{{ t('admin.accounts.quotaWindowHistory.models.input') }}</th>
          <th scope="col" class="px-2 py-2 text-right font-medium">{{ t('admin.accounts.quotaWindowHistory.models.output') }}</th>
          <th scope="col" class="px-2 py-2 text-right font-medium">{{ t('admin.accounts.quotaWindowHistory.models.cacheRead') }}</th>
          <th scope="col" class="px-2 py-2 text-right font-medium">{{ t('admin.accounts.quotaWindowHistory.models.cacheWrite') }}</th>
          <th scope="col" class="px-2 py-2 text-right font-medium">{{ t('admin.accounts.quotaWindowHistory.models.total') }}</th>
          <th scope="col" class="py-2 pl-2 text-right font-medium">{{ t('admin.accounts.quotaWindowHistory.models.cost') }}</th>
        </tr>
      </thead>
      <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
        <tr v-for="row in rows" :key="row.key" data-test="model-row" class="text-gray-700 dark:text-gray-200">
          <td class="max-w-[220px] py-2 pr-3">
            <div class="truncate font-medium" :title="row.model">{{ row.model }}</div>
            <div
              v-if="row.upstream_model && row.upstream_model !== row.model"
              class="truncate text-[11px] text-gray-400 dark:text-gray-500"
              :title="row.upstream_model"
            >
              {{ t('admin.accounts.quotaWindowHistory.models.upstreamModel') }}: {{ row.upstream_model }}
            </div>
          </td>
          <td class="px-2 py-2 text-right tabular-nums">{{ formatNumberLocaleString(row.requests) }}</td>
          <td class="px-2 py-2">
            <div class="flex items-center gap-2">
              <div class="h-1.5 w-16 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-600">
                <div class="h-full rounded-full bg-primary-500" :style="{ width: formatShare(row.requestShare) }"></div>
              </div>
              <span data-test="model-share" class="tabular-nums text-gray-500 dark:text-gray-400">
                {{ formatShare(row.requestShare) }}
              </span>
            </div>
          </td>
          <td class="px-2 py-2 text-right tabular-nums">{{ formatCompactNumber(row.input_tokens) }}</td>
          <td class="px-2 py-2 text-right tabular-nums">{{ formatCompactNumber(row.output_tokens) }}</td>
          <td class="px-2 py-2 text-right tabular-nums">{{ formatCompactNumber(row.cache_read_tokens) }}</td>
          <td class="px-2 py-2 text-right tabular-nums">{{ formatCompactNumber(row.cache_creation_tokens) }}</td>
          <td class="px-2 py-2 text-right font-semibold tabular-nums">{{ formatCompactNumber(row.total_tokens) }}</td>
          <td class="py-2 pl-2 text-right tabular-nums">
            <div>{{ formatCurrency(row.cost) }}</div>
            <div class="text-[11px] text-gray-400 dark:text-gray-500">
              {{ t('admin.accounts.quotaWindowHistory.models.userCost') }} {{ formatCurrency(row.user_cost) }}
            </div>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import type { QuotaWindowModelBreakdown } from '@/types'
import { formatCompactNumber, formatCurrency, formatNumberLocaleString } from '@/utils/format'
import { buildModelRows, formatShare } from '../quotaWindowHistory'

const props = defineProps<{ breakdown: QuotaWindowModelBreakdown[] }>()

const { t } = useI18n()

const rows = computed(() => buildModelRows(props.breakdown))
</script>
