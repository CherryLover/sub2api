<template>
  <div data-test="attribution-raw" class="overflow-hidden rounded-lg border border-gray-200 dark:border-dark-700">
    <div class="flex items-center justify-between gap-2 border-b border-gray-200 bg-gray-50 px-3 py-1.5 text-xs dark:border-dark-700 dark:bg-dark-800">
      <span class="font-semibold text-gray-600 dark:text-gray-300">{{ t('admin.ops.errorDiagnosis.raw.title') }}</span>
      <div class="flex items-center gap-1">
        <button
          v-if="isLong"
          type="button"
          data-test="raw-toggle"
          class="rounded px-2 py-0.5 text-gray-600 transition-colors hover:bg-gray-200 hover:text-gray-900 dark:text-gray-300 dark:hover:bg-dark-600 dark:hover:text-white"
          :aria-expanded="expanded"
          @click="expanded = !expanded"
        >{{ expanded ? t('admin.ops.errorDiagnosis.raw.collapse') : t('admin.ops.errorDiagnosis.raw.expand') }}</button>
        <button
          type="button"
          data-test="attribution-copy"
          class="rounded border border-gray-300 bg-white px-2 py-0.5 font-medium text-gray-700 transition-transform hover:border-primary-500 hover:text-primary-700 active:scale-95 disabled:cursor-not-allowed disabled:opacity-40 dark:border-dark-600 dark:bg-dark-900 dark:text-gray-200 dark:hover:text-primary-300"
          :disabled="!raw"
          @click="copy"
        >{{ copied ? '✓ ' : '' }}{{ t('admin.ops.errorDiagnosis.raw.copy') }}</button>
      </div>
    </div>
    <pre
      v-if="raw"
      data-test="raw-content"
      class="whitespace-pre-wrap break-all bg-white p-3 font-mono text-xs leading-relaxed text-gray-800 dark:bg-dark-900 dark:text-gray-200"
      :class="isLong && !expanded ? 'max-h-40 overflow-hidden' : 'max-h-[32rem] overflow-auto'"
    >{{ pretty }}</pre>
    <p v-else class="px-3 py-2 text-xs text-gray-400 dark:text-gray-500">{{ t('admin.ops.errorDiagnosis.raw.empty') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useClipboard } from '@/composables/useClipboard'
import { prettyRaw } from '@/utils/errorDiagnosis'

const RAW_COLLAPSE_LINES = 10
const RAW_COLLAPSE_CHARS = 800

const props = defineProps<{ raw: string }>()
const { t } = useI18n()
const { copied, copyToClipboard } = useClipboard()

const expanded = ref(false)
const pretty = computed(() => prettyRaw(props.raw))
const isLong = computed(
  () => pretty.value.length > RAW_COLLAPSE_CHARS || pretty.value.split('\n').length > RAW_COLLAPSE_LINES
)

// 复制原文而不是缩进后的版本，保证与上游返回逐字节一致
function copy() {
  copyToClipboard(props.raw, t('admin.ops.errorDiagnosis.raw.copied'))
}
</script>
