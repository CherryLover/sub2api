<template>
  <section
    data-test="cooldown-panel"
    class="rounded-2xl bg-white p-4 shadow-sm ring-1 ring-gray-900/5 dark:bg-dark-800 dark:ring-dark-700"
  >
    <header class="flex flex-wrap items-baseline justify-between gap-2">
      <div class="min-w-0">
        <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('admin.accounts.modelCooldown.panel.title') }}
        </h2>
        <p class="mt-0.5 text-[11px] text-gray-400 dark:text-gray-500">
          {{ t('admin.accounts.modelCooldown.panel.subtitle') }}
        </p>
      </div>
      <span v-if="rows.length > 0" data-test="cooldown-count" :class="['badge', activeCount > 0 ? 'badge-warning' : 'badge-gray']">
        {{ t('admin.accounts.modelCooldown.panel.count', { count: rows.length, active: activeCount }) }}
      </span>
    </header>

    <p v-if="loadFailed" data-test="cooldown-load-failed" class="mt-3 text-xs text-red-500 dark:text-red-400">
      {{ t('admin.accounts.modelCooldown.panel.loadFailed') }}
    </p>
    <p v-else-if="rows.length === 0" data-test="cooldown-empty" class="mt-3 text-xs text-gray-500 dark:text-gray-400">
      {{ t('admin.accounts.modelCooldown.panel.empty') }}
    </p>

    <!-- 始终展开的明细表：冷却中的行高亮，已恢复的行保留为历史 -->
    <div v-else class="mt-3 overflow-x-auto">
      <table data-test="cooldown-table" class="w-full min-w-[880px] text-left text-xs">
        <thead class="border-b border-gray-200 text-[11px] text-gray-500 dark:border-dark-600 dark:text-gray-400">
          <tr>
            <th
              v-for="column in COLUMNS"
              :key="column"
              scope="col"
              data-test="cooldown-th"
              class="whitespace-nowrap px-2 py-1.5 font-medium"
            >
              {{ t(`admin.accounts.modelCooldown.panel.columns.${column}`) }}
            </th>
          </tr>
        </thead>
        <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
          <tr
            v-for="row in rows"
            :key="row.model"
            data-test="cooldown-row"
            :data-kind="row.kind"
            :data-active="row.active ? 'true' : 'false'"
            :class="row.active ? 'bg-amber-50 dark:bg-amber-900/20' : 'text-gray-500 dark:text-gray-400'"
          >
            <td data-test="cooldown-model" class="max-w-[220px] truncate px-2 py-1.5 font-medium text-gray-900 dark:text-white">
              {{ row.model }}
            </td>
            <td data-test="cooldown-code" class="px-2 py-1.5 font-mono tabular-nums">{{ row.code }}</td>
            <td data-test="cooldown-reason" class="max-w-[240px] px-2 py-1.5" :title="row.message">
              <span :class="['whitespace-nowrap rounded px-1.5 py-0.5 font-medium', KIND_BADGE[row.kind]]">{{ row.reason }}</span>
              <span v-if="row.message" class="mt-0.5 block truncate text-[11px] text-gray-400 dark:text-gray-500">
                {{ row.message }}
              </span>
            </td>
            <td data-test="cooldown-suggested" class="whitespace-nowrap px-2 py-1.5" :title="row.source">{{ row.suggested }}</td>
            <td data-test="cooldown-actual" class="whitespace-nowrap px-2 py-1.5">{{ row.actual }}</td>
            <td data-test="cooldown-at" class="whitespace-nowrap px-2 py-1.5 tabular-nums">
              {{ row.at }}
              <span class="block text-[11px] text-gray-400 dark:text-gray-500">{{ row.ago }}</span>
            </td>
            <td data-test="cooldown-reset" class="whitespace-nowrap px-2 py-1.5 tabular-nums">{{ row.resetAt }}</td>
            <td
              data-test="cooldown-state"
              :class="[
                'whitespace-nowrap px-2 py-1.5 font-medium',
                row.active ? 'text-amber-700 dark:text-amber-300' : 'text-gray-400 dark:text-gray-500'
              ]"
            >
              {{ row.state }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup lang="ts">
/* ==========================================================================
 * 周期明细页「限流情况」：该账号近 24h 每个模型最近一次上游 429 / 502
 * --------------------------------------------------------------------------
 * 数据源：utils/modelCooldown#listThrottleEvents（model_throttle_last 为主，
 *        旧后端由当前冷却 + 最近事件拼出），最新在前。
 * 始终以表格完整展开（不折叠）：
 *   模型 · 状态码 · 上游错误 · 上游建议等待 · 实际冷却 · 触发时间 · 恢复时间 · 状态
 * 冷却中的行高亮；到期随共享心跳自动转为「已恢复」，保留为历史不消失。
 * ========================================================================== */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useNowTick } from '@/composables/useNowTick'
import type { Account } from '@/types'
import { formatRemaining } from '@/utils/cooldownTime'
import { throttleReasonLabel } from '@/utils/cooldownText'
import { formatDateTime } from '@/utils/format'
import {
  cooldownDecision,
  cooldownStatusCode,
  listThrottleEvents,
  throttleKind,
  type ThrottleEvent,
  type ThrottleKind
} from '@/utils/modelCooldown'

const NS = 'admin.accounts.modelCooldown.panel'
const EMPTY = '—'

const COLUMNS = ['model', 'statusCode', 'upstreamError', 'suggested', 'actual', 'triggeredAt', 'resetAt', 'state'] as const

const KIND_BADGE: Record<ThrottleKind, string> = {
  rate_limit: 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-200',
  overload: 'bg-rose-100 text-rose-800 dark:bg-rose-900/40 dark:text-rose-200',
  other: 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
}

const TIME_FORMAT: Intl.DateTimeFormatOptions = {
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false
}

const props = withDefaults(defineProps<{ account: Account | null; loadFailed?: boolean }>(), { loadFailed: false })

const { t } = useI18n()
const { now } = useNowTick()

/* ---------- 单元格文案 ---------- */

const timeLabel = (iso: string | null | undefined) => formatDateTime(iso, TIME_FORMAT) || EMPTY

/** 上游建议等待：305s（未采用）/ 30s / 上游未给出 */
function suggestedLabel(e: ThrottleEvent): string {
  const d = cooldownDecision(e.record)
  if (d.suggestedSeconds === null) return t(`${NS}.noSuggestion`)
  return d.applied ? `${d.suggestedSeconds}s` : t(`${NS}.notApplied`, { n: d.suggestedSeconds })
}

/** 实际冷却：5s / 默认 5s / — */
function actualLabel(e: ThrottleEvent): string {
  const d = cooldownDecision(e.record)
  if (d.effectiveSeconds === null) return d.isDefault ? t(`${NS}.defaultCooldown`) : EMPTY
  return d.isDefault ? t(`${NS}.defaultSeconds`, { n: d.effectiveSeconds }) : `${d.effectiveSeconds}s`
}

function stateLabel(e: ThrottleEvent): string {
  if (!e.active) return t(`${NS}.recovered`)
  return t(`${NS}.cooling`, { time: formatRemaining(e.untilMs - now.value) })
}

function toRow(e: ThrottleEvent) {
  const code = cooldownStatusCode(e.record)
  return {
    model: e.model,
    active: e.active,
    kind: throttleKind(e.record),
    code: code !== null ? String(code) : EMPTY,
    reason: throttleReasonLabel(t, e.record) || EMPTY,
    message: e.record.message || undefined,
    source: e.record.retry_after_source || undefined,
    suggested: suggestedLabel(e),
    actual: actualLabel(e),
    at: timeLabel(e.record.rate_limited_at),
    ago: Number.isFinite(e.atMs) ? t('admin.accounts.modelCooldown.text.ago', { time: formatRemaining(now.value - e.atMs) }) : '',
    resetAt: timeLabel(e.record.rate_limit_reset_at),
    state: stateLabel(e)
  }
}

const rows = computed(() => listThrottleEvents(props.account, now.value).map(toRow))
const activeCount = computed(() => rows.value.filter((r) => r.active).length)
</script>
