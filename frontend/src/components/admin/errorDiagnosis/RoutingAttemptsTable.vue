<template>
  <div class="overflow-hidden rounded-lg border border-gray-200 dark:border-dark-700">
    <div class="border-b border-gray-200 bg-gray-50 px-3 py-2 text-xs font-semibold text-gray-700 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-200">
      {{ t(`${NS}.attempts.title`) }}
    </div>
    <div class="overflow-x-auto">
      <table data-test="routing-attempts" class="min-w-full text-xs">
        <thead class="text-left text-gray-500 dark:text-gray-400">
          <tr>
            <th v-for="col in COLUMNS" :key="col" class="whitespace-nowrap px-3 py-2 font-semibold">{{ t(`${NS}.attempts.${col}`) }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
          <template v-for="a in sorted" :key="a.attempt">
            <tr data-test="routing-attempt-row" class="align-top text-gray-700 dark:text-gray-300">
              <td class="whitespace-nowrap px-3 py-2">
                <span
                  class="inline-flex h-5 w-5 items-center justify-center rounded-full text-[11px] font-bold text-white"
                  :class="isSuccess(a.status_code) ? 'bg-emerald-600' : 'bg-red-600'"
                >{{ a.attempt }}</span>
              </td>
              <td class="whitespace-nowrap px-3 py-2">
                <b class="text-gray-900 dark:text-white">{{ a.account_name || `#${a.account_id}` }}</b>
                <span v-if="a.account_name" class="ml-1 text-gray-400 dark:text-gray-500">#{{ a.account_id }}</span>
              </td>
              <td class="whitespace-nowrap px-3 py-2">
                <span
                  data-test="attempt-status"
                  class="rounded px-1.5 py-0.5 font-semibold"
                  :class="isSuccess(a.status_code)
                    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                    : 'bg-red-50 text-red-700 dark:bg-red-900/30 dark:text-red-300'"
                >{{ attemptResult(a.status_code) }}</span>
              </td>
              <td class="whitespace-nowrap px-3 py-2">
                <span
                  v-if="attemptErrorKind(a)"
                  data-test="attempt-kind"
                  class="rounded px-1.5 py-0.5 ring-1 ring-inset ring-gray-300 text-gray-700 dark:ring-dark-500 dark:text-gray-300"
                >{{ kindLabel(attemptErrorKind(a)) }}</span>
                <span v-else class="text-gray-400">—</span>
              </td>
              <td class="max-w-[20rem] px-3 py-2">
                <p
                  v-if="a.upstream_message"
                  data-test="attempt-message"
                  class="break-all font-mono text-[11px]"
                  :class="isOpen(a) ? '' : 'line-clamp-2'"
                  :title="a.upstream_message"
                >{{ a.upstream_message }}</p>
                <span v-else class="text-gray-400">—</span>
              </td>
              <td data-test="attempt-wait" class="whitespace-nowrap px-3 py-2">
                <template v-if="hasWait(a)">
                  <span data-test="attempt-wait-text" class="tabular-nums">{{ cooldownWaitLabel(t, attemptCooldownRecord(a)) || '—' }}</span>
                  <div
                    v-if="waitSourceLabel(t, a.retry_after_source)"
                    data-test="attempt-wait-source"
                    class="text-[11px] text-gray-500 dark:text-gray-400"
                    :title="a.retry_after_source"
                  >{{ waitSourceLabel(t, a.retry_after_source) }}</div>
                </template>
                <span v-else class="text-gray-400">—</span>
              </td>
              <td data-test="attempt-cooldown" class="min-w-[9rem] px-3 py-2">
                <CooldownBadge
                  v-if="a.cooldown_until"
                  :until="a.cooldown_until"
                  :now="now"
                  :model="a.cooldown_model"
                  :record="attemptCooldownRecord(a)"
                />
                <span v-else-if="a.cooldown_model" class="font-mono">{{ a.cooldown_model }}</span>
                <span v-else class="text-gray-400">—</span>
              </td>
              <td class="whitespace-nowrap px-3 py-2">
                <span v-if="nextLabel(a.next)" data-test="attempt-next">→ {{ nextLabel(a.next) }}</span>
                <span v-else class="text-gray-400">—</span>
              </td>
              <td class="whitespace-nowrap px-3 py-2 tabular-nums text-gray-500 dark:text-gray-400">{{ formatAttemptDuration(a.duration_ms) }}</td>
              <td class="whitespace-nowrap px-3 py-2">
                <button
                  v-if="headerCount(a) > 0"
                  type="button"
                  data-test="attempt-headers-toggle"
                  class="rounded border border-gray-300 bg-white px-2 py-0.5 text-gray-700 hover:border-primary-500 hover:text-primary-700 dark:border-dark-600 dark:bg-dark-900 dark:text-gray-200 dark:hover:text-primary-300"
                  :aria-expanded="isOpen(a)"
                  @click="toggle(a)"
                >{{ isOpen(a) ? t(`${NS}.headers.hide`) : t(`${NS}.headers.show`, { n: headerCount(a) }) }}</button>
                <span v-else class="text-gray-400">—</span>
              </td>
            </tr>
            <tr v-if="isOpen(a) && a.upstream_headers" data-test="routing-attempt-detail">
              <td :colspan="COLUMNS.length" class="bg-gray-50 px-3 py-2 dark:bg-dark-800">
                <UpstreamHeadersTable :headers="a.upstream_headers" />
              </td>
            </tr>
          </template>
          <tr data-test="routing-attempt-final">
            <td :colspan="COLUMNS.length" class="px-3 py-2 text-gray-700 dark:text-gray-200">
              <span aria-hidden="true" class="mr-1">■</span>
              <b>{{ t(`${NS}.attempts.final`) }}</b>
              · {{ t(`${NS}.attempts.finalStatus`, { status: statusCode }) }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<script setup lang="ts">
// ============================================================================
//  表二 · 尝试路径：每次上游尝试的状态 / 错误 / 等待 / 冷却 / 下一步，
//  行可展开看上游完整响应头（排查 retry-after、x-ratelimit-* 等非标头）。
// ============================================================================
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RoutingAttempt } from '@/types'
import { formatAttemptDuration } from '@/utils/routingLabels'
import { attemptErrorKind } from '@/utils/errorDiagnosis'
import { attemptCooldownRecord, waitSourceLabel } from '@/utils/errorDiagnosisChecks'
import { cooldownWaitLabel } from '@/utils/cooldownText'
import CooldownBadge from './CooldownBadge.vue'
import UpstreamHeadersTable from './UpstreamHeadersTable.vue'

const NS = 'admin.ops.errorDiagnosis'
const COLUMNS = ['attempt', 'account', 'status', 'kind', 'message', 'wait', 'cooldown', 'next', 'duration', 'headers'] as const
const KNOWN_KINDS = new Set(['rate_limit', 'upstream_error', 'network', 'timeout'])
const KNOWN_NEXT = new Set(['same_account', 'switch', 'give_up'])

const props = defineProps<{
  attempts: RoutingAttempt[]
  /** 最终返回给客户端的状态码 */
  statusCode: number
  /** 当前时间（毫秒），驱动冷却倒计时 */
  now: number
}>()
const { t } = useI18n()

const sorted = computed(() => [...props.attempts].sort((a, b) => a.attempt - b.attempt))
const open = ref(new Set<number>())

function isOpen(a: RoutingAttempt): boolean {
  return open.value.has(a.attempt)
}

function toggle(a: RoutingAttempt) {
  const next = new Set(open.value)
  if (!next.delete(a.attempt)) next.add(a.attempt)
  open.value = next
}

function headerCount(a: RoutingAttempt): number {
  return Object.keys(a.upstream_headers ?? {}).length
}

function hasWait(a: RoutingAttempt): boolean {
  return typeof a.retry_after_seconds === 'number' || typeof a.cooldown_seconds === 'number' || !!a.retry_after_source
}

function isSuccess(code: number): boolean {
  return code >= 200 && code < 300
}

function attemptResult(code: number): string {
  if (!code) return t('admin.routing.diagnosis.networkError')
  if (isSuccess(code)) return t('admin.routing.diagnosis.success', { code })
  return t('admin.routing.diagnosis.upstreamStatus', { code })
}

function kindLabel(kind: string): string {
  return KNOWN_KINDS.has(kind) ? t(`${NS}.errorKinds.${kind}`) : kind
}

function nextLabel(next: string | undefined): string {
  return next && KNOWN_NEXT.has(next) ? t(`admin.routing.next.${next}`) : ''
}
</script>
