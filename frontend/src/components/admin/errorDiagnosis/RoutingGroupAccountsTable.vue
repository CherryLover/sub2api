<template>
  <div class="overflow-hidden rounded-lg border border-gray-200 dark:border-dark-700">
    <div class="flex flex-wrap items-center justify-between gap-2 border-b border-gray-200 bg-gray-50 px-3 py-2 text-xs dark:border-dark-700 dark:bg-dark-800">
      <div class="flex flex-wrap items-center gap-2">
        <span class="font-semibold text-gray-700 dark:text-gray-200">{{ t(`${NS}.accounts.title`) }}</span>
        <span
          v-if="coolingCount > 0"
          data-test="accounts-cooling"
          class="rounded bg-orange-100 px-1.5 py-0.5 text-orange-800 dark:bg-orange-900/40 dark:text-orange-200"
        >{{ t(`${NS}.accounts.coolingCount`, { n: coolingCount }) }}</span>
        <span
          v-if="waiting !== null && waiting !== undefined"
          data-test="accounts-waiting"
          class="rounded px-1.5 py-0.5"
          :class="waiting > 0
            ? 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-200'
            : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'"
        >{{ t(`${NS}.accounts.waiting`, { n: waiting }) }}</span>
      </div>
      <button
        v-if="collapsible"
        type="button"
        data-test="accounts-filter-toggle"
        class="rounded border border-gray-300 bg-white px-2 py-0.5 text-gray-700 transition-colors hover:border-primary-500 hover:text-primary-700 dark:border-dark-600 dark:bg-dark-900 dark:text-gray-200 dark:hover:text-primary-300"
        :aria-pressed="onlyProblems"
        @click="onlyProblems = !onlyProblems"
      >{{ onlyProblems
        ? t(`${NS}.accounts.showAll`, { n: rows.length })
        : t(`${NS}.accounts.onlyProblems`, { n: problemCount }) }}</button>
    </div>

    <div class="overflow-x-auto">
      <table data-test="routing-accounts" class="min-w-full text-xs">
        <thead class="text-left text-gray-500 dark:text-gray-400">
          <tr>
            <th v-for="col in COLUMNS" :key="col" class="whitespace-nowrap px-3 py-2 font-semibold">
              {{ t(`${NS}.accounts.${col}`) }}
            </th>
          </tr>
        </thead>
        <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
          <tr
            v-for="v in views"
            :key="v.row.id"
            data-test="routing-account-row"
            :data-stage="v.row.stage"
            class="align-top text-gray-700 dark:text-gray-300"
          >
            <td class="whitespace-nowrap px-3 py-2">
              <b class="text-gray-900 dark:text-white">{{ v.row.name }}</b>
              <span class="ml-1 text-gray-400 dark:text-gray-500">#{{ v.row.id }}</span>
              <div data-test="account-platform" class="text-[11px] text-gray-500 dark:text-gray-400">{{ v.row.platform || '—' }}</div>
            </td>
            <td data-test="col-status" class="px-3 py-2">
              <CheckMark :value="v.verdicts.statusOk" :title="checkTitle('status', v.verdicts.statusOk, v.row.status)" />
            </td>
            <td data-test="col-quota-limited" class="px-3 py-2">
              <CheckMark neutral :value="v.verdicts.quotaLimited" :title="checkTitle('quotaLimited', v.verdicts.quotaLimited)" />
            </td>
            <td data-test="col-quota-ok" class="whitespace-nowrap px-3 py-2">
              <CheckMark :value="v.verdicts.quotaOk" :title="checkTitle('quotaOk', v.verdicts.quotaOk)" />
              <span v-if="v.quota" data-test="quota-pct" class="ml-1.5 tabular-nums text-gray-500 dark:text-gray-400">{{ v.quota }}</span>
            </td>
            <td data-test="col-model" class="px-3 py-2">
              <CheckMark :value="v.verdicts.modelSupported" :title="checkTitle('model', v.verdicts.modelSupported, model)" />
            </td>
            <td data-test="col-cooldown" class="min-w-[9rem] px-3 py-2">
              <CooldownBadge
                v-if="v.cooldown.until"
                :until="v.cooldown.until"
                :now="now"
                :reason="v.cooldown.reason"
                :source="v.cooldown.source"
              />
              <CheckMark
                v-else
                :value="v.verdicts.cooling === null ? null : !v.verdicts.cooling"
                :title="checkTitle('cooldown', v.verdicts.cooling === null ? null : !v.verdicts.cooling, model)"
              />
            </td>
            <td data-test="col-slot" class="whitespace-nowrap px-3 py-2">
              <CheckMark :value="v.verdicts.hasSlot" :title="checkTitle('slot', v.verdicts.hasSlot)" />
              <span data-test="slot-load" class="ml-1.5 tabular-nums">{{ loadText(v.row) }}</span>
              <span
                v-if="v.row.loadWaiting"
                data-test="slot-waiting"
                class="ml-1 rounded bg-amber-50 px-1 text-amber-800 dark:bg-amber-900/30 dark:text-amber-200"
              >{{ t(`${NS}.accounts.queued`, { n: v.row.loadWaiting }) }}</span>
            </td>
            <td class="min-w-[12rem] px-3 py-2">
              <span data-test="stage-badge" class="rounded px-1.5 py-0.5 font-medium" :class="stageClass(v.row.stage)">{{ stageLabel(v.row.stage) }}</span>
              <span v-if="v.row.attempts.length" data-test="account-attempts" class="ml-1 font-mono text-gray-500 dark:text-gray-400">{{ v.row.attempts.map((n) => `#${n}`).join(' ') }}</span>
              <div class="mt-1">
                <span
                  v-if="v.row.reason"
                  data-test="account-reason"
                  class="inline-block rounded px-1.5 py-0.5"
                  :class="routingReasonClass(v.row.reason)"
                >{{ candidateReasonLabel(t, v.row.reason, model) }}</span>
                <span v-else data-test="account-reason" class="text-gray-400">—</span>
                <span v-if="v.recover" data-test="account-recover" class="ml-1 text-gray-500 dark:text-gray-400" :title="formatRecoverTime(v.row.recoverAt)">{{ v.recover }}</span>
              </div>
              <div v-if="v.row.reasonDetail" class="mt-0.5 break-all text-[11px] text-gray-400 dark:text-gray-500">{{ v.row.reasonDetail }}</div>
            </td>
          </tr>
          <tr v-if="rows.length === 0" data-test="accounts-partial-empty">
            <td :colspan="COLUMNS.length" class="px-3 py-3 text-center text-gray-500 dark:text-gray-400">
              {{ t(`${NS}.accounts.partialEmpty`) }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <p
      v-if="legacyChecks"
      data-test="accounts-checks-inferred"
      class="border-t border-gray-100 px-3 py-1.5 text-[11px] text-gray-400 dark:border-dark-700 dark:text-gray-500"
    >{{ t(`${NS}.accounts.checksInferred`) }}</p>
    <p
      v-if="partial"
      data-test="accounts-partial-hint"
      class="border-t border-gray-100 px-3 py-1.5 text-[11px] text-amber-700 dark:border-dark-700 dark:text-amber-300"
    >{{ t(`${NS}.accounts.partial`) }}</p>
    <p
      v-if="fromCandidates"
      data-test="accounts-legacy-hint"
      class="border-t border-gray-100 px-3 py-1.5 text-[11px] text-gray-400 dark:border-dark-700 dark:text-gray-500"
    >{{ t(`${NS}.accounts.fromCandidates`) }}</p>
  </div>
</template>

<script setup lang="ts">
// ============================================================================
//  表一 · 分组账号：每个账号逐项检查（状态 / 额度 / 模型 / 冷却 / 空位）+ 选号阶段
//  后端 checks 缺省（旧记录）时由 accountVerdicts 推断，推断不出的显示 —。
// ============================================================================
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RoutingAccountStage, RoutingAttempt } from '@/types'
import { candidateReasonLabel, formatRecoverTime, isConfigReason, routingReasonClass } from '@/utils/routingLabels'
import {
  ACCOUNTS_COLLAPSE_THRESHOLD,
  ACCOUNT_STAGES,
  STAGE_CLASS,
  formatRecoverRelative,
  isProblemRow,
  type GroupAccountRow
} from '@/utils/errorDiagnosis'
import { remainingMs } from '@/utils/cooldownTime'
import { accountCooldown, accountVerdicts, formatPct } from '@/utils/errorDiagnosisChecks'
import CheckMark from './CheckMark.vue'
import CooldownBadge from './CooldownBadge.vue'

const NS = 'admin.ops.errorDiagnosis'
const COLUMNS = ['account', 'status', 'quotaLimited', 'quotaOk', 'model', 'cooldown', 'slot', 'stage'] as const
type CheckKey = 'status' | 'quotaLimited' | 'quotaOk' | 'model' | 'cooldown' | 'slot'

const props = defineProps<{
  rows: GroupAccountRow[]
  model?: string
  attempts?: RoutingAttempt[]
  /** 当前时间（毫秒），由面板统一按秒刷新，驱动冷却倒计时 */
  now: number
  /** 网关排队总数；旧数据为 null 不展示 */
  waiting?: number | null
  /** 旧数据：明细来自 candidates 而非分组全量快照 */
  fromCandidates?: boolean
  /** 部分快照：健康账号已省略，rows 可能为空 */
  partial?: boolean
}>()
const { t } = useI18n()

const problemCount = computed(() => props.rows.filter(isProblemRow).length)
// 只有「账号多、且问题账号是其中一部分」时筛选才有意义
const collapsible = computed(
  () => props.rows.length > ACCOUNTS_COLLAPSE_THRESHOLD && problemCount.value > 0 && problemCount.value < props.rows.length
)
const onlyProblems = ref(collapsible.value)
const visibleRows = computed(() => (collapsible.value && onlyProblems.value ? props.rows.filter(isProblemRow) : props.rows))

/** 每行一次算好：检查结果 / 冷却 / 额度百分比 / 恢复时间 */
const views = computed(() =>
  visibleRows.value.map((row) => ({
    row,
    verdicts: accountVerdicts(row, props.now),
    cooldown: accountCooldown(row, props.attempts ?? []),
    quota: quotaText(row),
    recover: recoverText(row)
  }))
)

const coolingCount = computed(
  () => props.rows.filter((r) => (remainingMs(accountCooldown(r, props.attempts ?? []).until, props.now) ?? 0) > 0).length
)
const legacyChecks = computed(() => props.rows.length > 0 && props.rows.every((r) => !r.checks))

function checkTitle(key: CheckKey, value: boolean | null, detail?: string): string {
  const state = value === null ? 'unknown' : value ? 'yes' : 'no'
  return t(`${NS}.checks.${key}.${state}`, { detail: detail || '-' })
}

const QUOTA_WINDOWS = [['5h', 'quota5hPct'], ['7d', 'quota7dPct']] as const

/** 额度已用：5h 42% · 7d 88%；没有的窗口不显示 */
function quotaText(r: GroupAccountRow): string {
  return QUOTA_WINDOWS
    .map(([label, key]) => (formatPct(r[key]) ? `${label} ${formatPct(r[key])}` : ''))
    .filter(Boolean)
    .join(' · ')
}

function isKnownStage(stage: string): stage is RoutingAccountStage {
  return ACCOUNT_STAGES.includes(stage as RoutingAccountStage)
}

function stageLabel(stage: string): string {
  return isKnownStage(stage) ? t(`${NS}.stages.${stage}`) : stage
}

function stageClass(stage: string): string {
  return STAGE_CLASS[isKnownStage(stage) ? stage : 'not_in_pool']
}

function recoverText(r: GroupAccountRow): string {
  if (r.recoverAt) return formatRecoverRelative(t, r.recoverAt, props.now)
  return isConfigReason(r.reason) ? t('admin.routing.diagnosis.needsConfig') : ''
}

function loadText(r: GroupAccountRow): string {
  if (r.loadMax > 0) return `${r.loadCurrent}/${r.loadMax}`
  return r.loadCurrent > 0 ? String(r.loadCurrent) : '—'
}
</script>
