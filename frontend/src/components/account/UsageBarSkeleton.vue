<template>
  <div class="space-y-1.5" data-test="usage-bar-skeleton">
    <div v-for="row in rows" :key="row" class="flex items-center gap-1">
      <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
      <div class="h-1.5 w-8 animate-pulse rounded-full bg-gray-200 dark:bg-gray-700"></div>
      <div class="h-3 w-[32px] animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
    </div>
  </div>
</template>

<script setup lang="ts">
/* ==========================================================================
 * 用量窗口加载骨架：每行 = 标签 · 进度条 · 百分比，与 UsageProgressBar 对齐
 * 从 AccountUsageCell 抽出，原先五处逐字复制。
 * ========================================================================== */
withDefaults(defineProps<{ rows?: number }>(), { rows: 1 })
</script>
