<template>
  <!-- 模型冷却：秒级倒计时 + 模型 · 上游错误 · 上游建议 vs 实际冷却 · 来源；两张表共用 -->
  <div data-test="cooldown" class="space-y-0.5" :title="untilTitle">
    <span
      v-if="left !== null"
      data-test="cooldown-countdown"
      class="inline-block rounded px-1.5 py-0.5 font-medium tabular-nums"
      :class="left > 0
        ? 'bg-orange-100 text-orange-800 dark:bg-orange-900/40 dark:text-orange-200'
        : 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-400'"
    >{{ left > 0
      ? t('admin.ops.errorDiagnosis.cooldown.remaining', { time: formatRemaining(left) })
      : t('admin.ops.errorDiagnosis.cooldown.expired') }}</span>
    <div v-if="details" data-test="cooldown-detail" class="text-[11px] text-gray-500 dark:text-gray-400">{{ details }}</div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ModelCooldownRecord } from '@/types'
import { formatRecoverTime } from '@/utils/routingLabels'
import { formatRemaining, remainingMs } from '@/utils/cooldownTime'
import { cooldownSummary } from '@/utils/cooldownText'
import { waitSourceLabel } from '@/utils/errorDiagnosisChecks'

const props = defineProps<{
  until: string | null
  now: number
  /** 冷却记录：上游错误 / 上游建议 / 是否采用 / 实际冷却 */
  record?: ModelCooldownRecord
  model?: string
}>()
const { t } = useI18n()

const left = computed(() => remainingMs(props.until, props.now))
const untilTitle = computed(() => (props.until ? formatRecoverTime(props.until) : ''))

const details = computed(() => {
  const source = waitSourceLabel(t, props.record?.retry_after_source)
  return [props.model, cooldownSummary(t, props.record), source].filter(Boolean).join(' · ')
})
</script>
