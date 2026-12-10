<template>
  <!-- 上游完整响应头：key/value 等宽排列，一键复制为 `key: value` 纯文本 -->
  <div data-test="upstream-headers" class="overflow-hidden rounded border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-900">
    <div class="flex items-center justify-between gap-2 border-b border-gray-200 bg-gray-50 px-2 py-1 text-[11px] dark:border-dark-700 dark:bg-dark-800">
      <span class="font-semibold text-gray-600 dark:text-gray-300">{{ t('admin.ops.errorDiagnosis.headers.title', { n: entries.length }) }}</span>
      <button
        type="button"
        data-test="headers-copy"
        class="rounded border border-gray-300 bg-white px-2 py-0.5 font-medium text-gray-700 transition-transform hover:border-primary-500 hover:text-primary-700 active:scale-95 dark:border-dark-600 dark:bg-dark-900 dark:text-gray-200 dark:hover:text-primary-300"
        @click="copy"
      >{{ copied ? '✓ ' : '' }}{{ t('admin.ops.errorDiagnosis.headers.copy') }}</button>
    </div>
    <table class="w-full font-mono text-[11px]">
      <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
        <tr v-for="[key, value] in entries" :key="key" data-test="header-row">
          <td class="w-1/3 whitespace-nowrap px-2 py-1 align-top text-gray-500 dark:text-gray-400">{{ key }}</td>
          <td
            class="break-all px-2 py-1"
            :class="value === REDACTED ? 'italic text-gray-400 dark:text-gray-500' : 'text-gray-800 dark:text-gray-200'"
          >{{ value }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useClipboard } from '@/composables/useClipboard'
import { headerEntries, headersText } from '@/utils/errorDiagnosisChecks'

const REDACTED = '[redacted]'

const props = defineProps<{ headers: Record<string, string> }>()
const { t } = useI18n()
const { copied, copyToClipboard } = useClipboard()

const entries = computed(() => headerEntries(props.headers))

function copy() {
  copyToClipboard(headersText(props.headers), t('admin.ops.errorDiagnosis.headers.copied'))
}
</script>
