<template>
  <div class="overflow-hidden rounded-lg border border-gray-200 dark:border-dark-700">
    <div class="border-b border-gray-200 bg-gray-50 px-3 py-2 text-xs font-semibold text-gray-700 dark:border-dark-700 dark:bg-dark-800 dark:text-gray-200">
      {{ t('admin.ops.errorDiagnosis.timeline.title') }}
    </div>
    <ol data-test="routing-attempts" class="px-3 pt-3">
      <li v-for="a in sorted" :key="a.attempt" data-test="routing-attempt-row" class="flex gap-3">
        <div class="flex flex-col items-center">
          <span
            class="flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-[11px] font-bold"
            :class="isSuccess(a.status_code)
              ? 'bg-emerald-600 text-white'
              : 'bg-red-600 text-white'"
          >{{ a.attempt }}</span>
          <span aria-hidden="true" class="my-1 w-px flex-1 bg-gray-200 dark:bg-dark-600" />
        </div>
        <div class="min-w-0 flex-1 space-y-1 pb-3 text-xs">
          <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span class="text-gray-500 dark:text-gray-400">{{ t('admin.routing.diagnosis.nth', { n: a.attempt }) }}</span>
            <b class="text-gray-900 dark:text-white">{{ a.account_name || `#${a.account_id}` }}</b>
            <span
              data-test="attempt-status"
              class="rounded px-1.5 py-0.5 font-semibold"
              :class="isSuccess(a.status_code)
                ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
                : 'bg-red-50 text-red-700 dark:bg-red-900/30 dark:text-red-300'"
            >{{ attemptResult(a.status_code) }}</span>
            <span
              v-if="attemptErrorKind(a)"
              data-test="attempt-kind"
              class="rounded px-1.5 py-0.5 ring-1 ring-inset ring-gray-300 text-gray-700 dark:ring-dark-500 dark:text-gray-300"
            >{{ kindLabel(attemptErrorKind(a)) }}</span>
            <span class="tabular-nums text-gray-500 dark:text-gray-400">{{ formatAttemptDuration(a.duration_ms) }}</span>
            <span v-if="nextLabel(a.next)" data-test="attempt-next" class="text-gray-500 dark:text-gray-400">→ {{ nextLabel(a.next) }}</span>
          </div>
          <p
            v-if="a.upstream_message"
            data-test="attempt-message"
            class="break-all rounded bg-gray-50 px-2 py-1 font-mono text-[11px] text-gray-700 dark:bg-dark-800 dark:text-gray-300"
          >{{ a.upstream_message }}</p>
        </div>
      </li>
      <li data-test="routing-attempt-final" class="flex items-center gap-3 pb-3 text-xs">
        <span aria-hidden="true" class="flex h-6 w-6 shrink-0 items-center justify-center rounded-full bg-gray-900 text-[10px] text-white dark:bg-white dark:text-gray-900">■</span>
        <span class="text-gray-700 dark:text-gray-200">
          <b>{{ t('admin.ops.errorDiagnosis.timeline.final') }}</b>
          · {{ t('admin.ops.errorDiagnosis.timeline.finalStatus', { status: statusCode }) }}
        </span>
      </li>
    </ol>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RoutingAttempt } from '@/types'
import { formatAttemptDuration } from '@/utils/routingLabels'
import { attemptErrorKind } from '@/utils/errorDiagnosis'

const props = defineProps<{
  attempts: RoutingAttempt[]
  /** 最终返回给客户端的状态码 */
  statusCode: number
}>()
const { t } = useI18n()

const KNOWN_KINDS = new Set(['rate_limit', 'upstream_error', 'network', 'timeout'])
const KNOWN_NEXT = new Set(['same_account', 'switch', 'give_up'])

const sorted = computed(() => [...props.attempts].sort((a, b) => a.attempt - b.attempt))

function isSuccess(code: number): boolean {
  return code >= 200 && code < 300
}

function attemptResult(code: number): string {
  if (!code) return t('admin.routing.diagnosis.networkError')
  if (isSuccess(code)) return t('admin.routing.diagnosis.success', { code })
  return t('admin.routing.diagnosis.upstreamStatus', { code })
}

function kindLabel(kind: string): string {
  return KNOWN_KINDS.has(kind) ? t(`admin.ops.errorDiagnosis.errorKinds.${kind}`) : kind
}

function nextLabel(next: string | undefined): string {
  return next && KNOWN_NEXT.has(next) ? t(`admin.routing.next.${next}`) : ''
}
</script>
