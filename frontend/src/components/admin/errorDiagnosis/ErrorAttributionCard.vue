<template>
  <section
    data-test="error-attribution"
    :data-category="attribution.category"
    class="relative overflow-hidden rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-900"
  >
    <span aria-hidden="true" class="absolute inset-y-0 left-0 w-1.5" :class="style.accent" />
    <div class="space-y-3 py-3 pl-5 pr-4">
      <header class="flex flex-wrap items-center gap-x-3 gap-y-2">
        <span class="text-xs font-semibold text-gray-500 dark:text-gray-400">{{ t('admin.ops.errorDiagnosis.attributionTitle') }}</span>
        <span
          data-test="attribution-category"
          class="inline-flex items-center rounded-md px-2.5 py-1 text-sm font-bold ring-1 ring-inset"
          :class="style.badge"
        >{{ t(`admin.ops.errorDiagnosis.categories.${attribution.category}`) }}</span>
        <span data-test="attribution-status" class="inline-flex items-center gap-1.5 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.ops.errorDiagnosis.clientStatus') }}
          <b class="font-mono text-sm tabular-nums text-gray-900 dark:text-white">{{ attribution.clientStatus || '—' }}</b>
          <span aria-hidden="true" class="text-gray-300 dark:text-dark-500">/</span>
          {{ t('admin.ops.errorDiagnosis.upstreamStatus') }}
          <b class="font-mono text-sm tabular-nums text-gray-900 dark:text-white">{{ attribution.upstreamStatus ?? '—' }}</b>
        </span>
        <span
          v-if="requestId"
          data-test="attribution-request-id"
          class="ml-auto font-mono text-[11px] text-gray-400 dark:text-gray-500"
        >{{ t('admin.ops.errorDiagnosis.requestId') }} {{ requestId }}</span>
      </header>

      <div class="flex flex-wrap items-baseline gap-x-2 gap-y-1">
        <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.ops.errorDiagnosis.rule') }}</span>
        <span data-test="attribution-rule" class="text-sm font-semibold text-gray-900 dark:text-white">{{ ruleLabel }}</span>
        <code
          v-if="ruleLabel !== attribution.rule"
          class="rounded bg-gray-100 px-1.5 py-0.5 font-mono text-[11px] text-gray-600 dark:bg-dark-800 dark:text-gray-300"
        >{{ attribution.rule }}</code>
      </div>

      <p
        v-if="summary"
        data-test="attribution-summary"
        class="break-words text-sm leading-relaxed text-gray-800 dark:text-gray-200"
      >{{ summary }}</p>

      <RawResponseBlock :raw="attribution.raw" />

      <p v-if="attribution.derived" data-test="attribution-derived" class="text-[11px] text-gray-400 dark:text-gray-500">
        {{ t('admin.ops.errorDiagnosis.derivedHint') }}
      </p>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ATTRIBUTION_STYLE, attributionRuleLabel, localizedSummary, type ResolvedAttribution } from '@/utils/errorDiagnosis'
import { routingReasonLabel } from '@/utils/routingLabels'
import RawResponseBlock from './RawResponseBlock.vue'

const props = defineProps<{
  attribution: ResolvedAttribution
  requestId?: string
}>()
const { t, locale } = useI18n()

const style = computed(() => ATTRIBUTION_STYLE[props.attribution.category])
const ruleLabel = computed(() =>
  attributionRuleLabel(t, props.attribution.rule, (code) => routingReasonLabel(t, code))
)
// 后端 summary 是中文句子；非中文界面标题已由分类徽标 + 规则文案本地化，这里只留错误正文
const summary = computed(() => localizedSummary(props.attribution.summary, locale.value))
</script>
