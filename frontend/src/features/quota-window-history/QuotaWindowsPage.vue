<template>
  <ModelErrorSummaryView v-if="view === 'models'" />
  <QuotaWindowHistoryView v-else />
</template>

<script setup lang="ts">
/* ==========================================================================
 * 周期明细页路由入口：按 ?view= 在两种视图之间切换
 * --------------------------------------------------------------------------
 *   缺省          → QuotaWindowHistoryView（按账号，原有页面）
 *   view=models   → ModelErrorSummaryView（按模型汇总上游错误）
 * 两个视图互不感知：切换即卸载另一方，各自的 watch / 定时器随之释放。
 * ========================================================================== */
import { computed } from 'vue'
import { useRoute } from 'vue-router'

import QuotaWindowHistoryView from './QuotaWindowHistoryView.vue'
import ModelErrorSummaryView from './model-summary/ModelErrorSummaryView.vue'
import { parseQuotaWindowView } from './entry'

const route = useRoute()
const view = computed(() => parseQuotaWindowView(route.query.view))
</script>
