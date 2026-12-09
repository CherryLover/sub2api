<template>
  <span class="block min-w-0">
    <span class="block truncate text-[11px] text-gray-500 dark:text-gray-400">{{ label }}</span>
    <span class="block truncate text-sm font-semibold tabular-nums text-gray-900 dark:text-white">
      <slot />
    </span>
    <slot name="extra" />
  </span>
</template>

<script setup lang="ts">
defineProps<{ label: string }>()
</script>
