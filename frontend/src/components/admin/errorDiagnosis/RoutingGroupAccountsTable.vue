<template>
  <div class="overflow-hidden rounded-lg border border-gray-200 dark:border-dark-700">
    <div class="flex flex-wrap items-center justify-between gap-2 border-b border-gray-200 bg-gray-50 px-3 py-2 text-xs dark:border-dark-700 dark:bg-dark-800">
      <span class="font-semibold text-gray-700 dark:text-gray-200">{{ t('admin.ops.errorDiagnosis.accounts.title') }}</span>
      <button
        v-if="collapsible"
        type="button"
        data-test="accounts-filter-toggle"
        class="rounded border border-gray-300 bg-white px-2 py-0.5 text-gray-700 transition-colors hover:border-primary-500 hover:text-primary-700 dark:border-dark-600 dark:bg-dark-900 dark:text-gray-200 dark:hover:text-primary-300"
        :aria-pressed="onlyProblems"
        @click="onlyProblems = !onlyProblems"
      >{{ onlyProblems
        ? t('admin.ops.errorDiagnosis.accounts.showAll', { n: rows.length })
        : t('admin.ops.errorDiagnosis.accounts.onlyProblems', { n: problemCount }) }}</button>
    </div>

    <div class="overflow-x-auto">
      <table data-test="routing-accounts" class="min-w-full text-xs">
        <thead class="text-left text-gray-500 dark:text-gray-400">
          <tr>
            <th v-for="col in columns" :key="col" class="whitespace-nowrap px-3 py-2 font-semibold">
              {{ t(`admin.ops.errorDiagnosis.accounts.${col}`) }}
            </th>
          </tr>
        </thead>
        <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
          <tr
            v-for="r in visibleRows"
            :key="r.id"
            data-test="routing-account-row"
            :data-stage="r.stage"
            class="text-gray-700 dark:text-gray-300"
          >
            <td class="whitespace-nowrap px-3 py-2">
              <b class="text-gray-900 dark:text-white">{{ r.name }}</b>
              <span class="ml-1 text-gray-400 dark:text-gray-500">#{{ r.id }}</span>
            </td>
            <td class="whitespace-nowrap px-3 py-2">{{ r.platform || '—' }}</td>
            <td class="whitespace-nowrap px-3 py-2">
              <span data-test="stage-badge" class="rounded px-1.5 py-0.5 font-medium" :class="stageClass(r.stage)">{{ stageLabel(r.stage) }}</span>
            </td>
            <td class="min-w-[12rem] px-3 py-2">
              <span
                v-if="r.reason"
                data-test="account-reason"
                class="inline-block rounded px-1.5 py-0.5"
                :class="routingReasonClass(r.reason)"
              >{{ candidateReasonLabel(t, r.reason, model) }}</span>
              <span v-else data-test="account-reason">—</span>
              <div v-if="r.reasonDetail" class="mt-0.5 break-all text-[11px] text-gray-400 dark:text-gray-500">{{ r.reasonDetail }}</div>
            </td>
            <td class="whitespace-nowrap px-3 py-2" :title="formatRecoverTime(r.recoverAt)">{{ recoverText(r) }}</td>
            <td class="whitespace-nowrap px-3 py-2 tabular-nums">{{ loadText(r) }}</td>
            <td class="whitespace-nowrap px-3 py-2 font-mono">{{ r.attempts.map((n) => `#${n}`).join(' ') || '—' }}</td>
          </tr>
          <tr v-if="rows.length === 0" data-test="accounts-partial-empty">
            <td :colspan="columns.length" class="px-3 py-3 text-center text-gray-500 dark:text-gray-400">
              {{ t('admin.ops.errorDiagnosis.accounts.partialEmpty') }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <p
      v-if="partial"
      data-test="accounts-partial-hint"
      class="border-t border-gray-100 px-3 py-1.5 text-[11px] text-amber-700 dark:border-dark-700 dark:text-amber-300"
    >{{ t('admin.ops.errorDiagnosis.accounts.partial') }}</p>
    <p
      v-if="fromCandidates"
      data-test="accounts-legacy-hint"
      class="border-t border-gray-100 px-3 py-1.5 text-[11px] text-gray-400 dark:border-dark-700 dark:text-gray-500"
    >{{ t('admin.ops.errorDiagnosis.accounts.fromCandidates') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RoutingAccountStage } from '@/types'
import { candidateReasonLabel, formatRecoverTime, isConfigReason, routingReasonClass } from '@/utils/routingLabels'
import {
  ACCOUNTS_COLLAPSE_THRESHOLD,
  ACCOUNT_STAGES,
  STAGE_CLASS,
  formatRecoverRelative,
  isProblemRow,
  type GroupAccountRow
} from '@/utils/errorDiagnosis'

const props = defineProps<{
  rows: GroupAccountRow[]
  model?: string
  /** 旧数据：明细来自 candidates 而非分组全量快照 */
  fromCandidates?: boolean
  /** 部分快照：健康账号已省略，rows 可能为空 */
  partial?: boolean
}>()
const { t } = useI18n()

const columns = ['account', 'platform', 'stage', 'reason', 'recover', 'load', 'attempts'] as const

const problemCount = computed(() => props.rows.filter(isProblemRow).length)
// 只有「账号多、且问题账号是其中一部分」时筛选才有意义
const collapsible = computed(
  () => props.rows.length > ACCOUNTS_COLLAPSE_THRESHOLD && problemCount.value > 0 && problemCount.value < props.rows.length
)
const onlyProblems = ref(collapsible.value)
const visibleRows = computed(() => (collapsible.value && onlyProblems.value ? props.rows.filter(isProblemRow) : props.rows))

function isKnownStage(stage: string): stage is RoutingAccountStage {
  return ACCOUNT_STAGES.includes(stage as RoutingAccountStage)
}

function stageLabel(stage: string): string {
  return isKnownStage(stage) ? t(`admin.ops.errorDiagnosis.stages.${stage}`) : stage
}

function stageClass(stage: string): string {
  return STAGE_CLASS[isKnownStage(stage) ? stage : 'not_in_pool']
}

function recoverText(r: GroupAccountRow): string {
  if (r.recoverAt) return formatRecoverRelative(t, r.recoverAt) || '—'
  return isConfigReason(r.reason) ? t('admin.routing.diagnosis.needsConfig') : '—'
}

function loadText(r: GroupAccountRow): string {
  if (r.loadMax > 0) return `${r.loadCurrent}/${r.loadMax}`
  return r.loadCurrent > 0 ? String(r.loadCurrent) : '—'
}
</script>
