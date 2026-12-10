<template>
  <!-- 三值检查：✓ / ✗ / —（旧记录没有这项）；neutral = 只陈述事实，不分好坏 -->
  <span
    data-test="check"
    :data-value="value === null ? 'unknown' : String(value)"
    :title="title"
    :aria-label="title"
    class="inline-flex h-5 w-5 cursor-help items-center justify-center rounded-full text-[11px] font-bold"
    :class="toneClass"
  >{{ value === null ? '—' : value ? '✓' : '✗' }}</span>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  value: boolean | null
  title: string
  neutral?: boolean
}>()

const toneClass = computed(() => {
  if (props.value === null) return 'text-gray-400 dark:text-gray-500'
  if (props.neutral) return 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-200'
  return props.value
    ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300'
    : 'bg-red-50 text-red-700 dark:bg-red-900/30 dark:text-red-300'
})
</script>
