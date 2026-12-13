<template>
  <section
    data-test="model-error-table"
    class="rounded-2xl bg-white p-4 shadow-sm ring-1 ring-gray-900/5 dark:bg-dark-800 dark:ring-dark-700"
  >
    <header class="mb-2 flex flex-wrap items-baseline justify-between gap-2 px-1">
      <h2 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t(`${NS}.title`) }}</h2>
      <span data-test="model-count" class="text-[11px] text-gray-400 dark:text-gray-500">
        {{ t(`${NS}.count`, { count: rows.length }) }}
      </span>
    </header>
    <div class="overflow-x-auto">
      <table class="w-full min-w-[880px] text-left text-xs">
        <thead class="border-b border-gray-200 text-[11px] text-gray-500 dark:border-dark-600 dark:text-gray-400">
          <tr>
            <th scope="col" class="w-8 px-2 py-2"></th>
            <th
              v-for="column in COLUMNS"
              :key="column"
              scope="col"
              data-test="model-th"
              :title="column === 'noAccount' ? t(`${NS}.noAccountHint`) : undefined"
              :class="['whitespace-nowrap px-2 py-2 font-medium', column === 'model' || column === 'lastAt' ? '' : 'text-right']"
            >
              {{ t(`${NS}.columns.${column}`) }}
            </th>
          </tr>
        </thead>
        <tbody>
          <template v-for="row in rows" :key="row.model">
            <tr
              data-test="model-row"
              :data-model="row.model"
              class="cursor-pointer border-b border-gray-100 hover:bg-gray-50 dark:border-dark-700 dark:hover:bg-dark-700/40"
              :aria-expanded="isOpen(row.model)"
              @click="toggle(row.model)"
            >
              <td class="px-2 py-2 text-gray-400">
                <button
                  type="button"
                  data-test="model-toggle"
                  :aria-label="t(isOpen(row.model) ? `${NS}.collapse` : `${NS}.expand`)"
                  class="inline-flex"
                  @click.stop="toggle(row.model)"
                >
                  <Icon name="chevronRight" size="xs" :class="['transition-transform', isOpen(row.model) ? 'rotate-90' : '']" />
                </button>
              </td>
              <td data-test="model-name" class="max-w-[260px] truncate px-2 py-2 font-medium text-gray-900 dark:text-white" :title="row.model">
                {{ row.model }}
              </td>
              <td data-test="model-total" class="px-2 py-2 text-right font-semibold tabular-nums text-gray-900 dark:text-white">
                {{ row.total }}
              </td>
              <td data-test="model-accounts" class="px-2 py-2 text-right tabular-nums">{{ row.account_count }}</td>
              <td data-test="model-429" :class="countClass(row.count_429, 'text-amber-700 dark:text-amber-300')">{{ row.count_429 }}</td>
              <td data-test="model-5xx" :class="countClass(row.count_5xx, 'text-rose-700 dark:text-rose-300')">{{ row.count_5xx }}</td>
              <td data-test="model-other" :class="countClass(row.count_other, 'text-gray-700 dark:text-gray-200')">{{ row.count_other }}</td>
              <td data-test="model-no-account" :class="countClass(row.no_account_count, 'text-violet-700 dark:text-violet-300')">
                {{ row.no_account_count || EMPTY }}
              </td>
              <td data-test="model-last-at" class="whitespace-nowrap px-2 py-2 tabular-nums text-gray-600 dark:text-gray-300">
                {{ formatDateTime(row.last_at, TIME_FORMAT) || EMPTY }}
              </td>
            </tr>
            <tr v-if="isOpen(row.model)" data-test="model-detail">
              <td></td>
              <td :colspan="COLUMNS.length" class="bg-gray-50/60 px-2 pb-3 pt-1 dark:bg-dark-900/30">
                <ModelErrorAccountTable :accounts="row.accounts" />
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup lang="ts">
/* ==========================================================================
 * 「按模型汇总」主表：一模型一行，点击行展开账号子表
 * --------------------------------------------------------------------------
 *   模型 · 错误总数 · 账号数 · 429 · 5xx · 其他 · 无可用账号 · 最近发生
 * 默认按错误总数倒序；展开状态按模型名记忆，刷新数据后仍保持。
 * ========================================================================== */
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import Icon from '@/components/icons/Icon.vue'
import { formatDateTime } from '@/utils/format'
import ModelErrorAccountTable from './ModelErrorAccountTable.vue'
import { sortModelErrors, type ModelErrorItem } from './modelErrorSummary'

const NS = 'admin.accounts.quotaWindowHistory.modelSummary'
const EMPTY = '—'
const COLUMNS = ['model', 'total', 'accounts', 'count429', 'count5xx', 'countOther', 'noAccount', 'lastAt'] as const

const TIME_FORMAT: Intl.DateTimeFormatOptions = {
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  hour12: false
}

const props = defineProps<{ items: ModelErrorItem[] }>()

const { t } = useI18n()
const expanded = ref(new Set<string>())

const rows = computed(() => sortModelErrors(props.items))

function isOpen(model: string): boolean {
  return expanded.value.has(model)
}

function toggle(model: string): void {
  const next = new Set(expanded.value)
  if (!next.delete(model)) next.add(model)
  expanded.value = next
}

/** 计数为 0 的格子灰掉，非 0 才上色，一眼看出问题集中在哪一档 */
function countClass(count: number, tone: string): string {
  return `px-2 py-2 text-right tabular-nums ${count > 0 ? `font-medium ${tone}` : 'text-gray-300 dark:text-gray-600'}`
}
</script>
