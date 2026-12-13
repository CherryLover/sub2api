<template>
  <div
    role="tablist"
    data-test="view-switch"
    :aria-label="t('admin.accounts.quotaWindowHistory.views.label')"
    class="inline-flex h-9 rounded-xl bg-white p-1 shadow-sm ring-1 ring-gray-900/5 dark:bg-dark-800 dark:ring-dark-700"
  >
    <button
      v-for="view in QUOTA_WINDOW_VIEWS"
      :key="view"
      type="button"
      role="tab"
      :aria-selected="view === current"
      :data-test="`view-${view}`"
      :class="[
        'min-w-[96px] rounded-lg px-3 text-sm font-medium transition-all duration-150 active:scale-95',
        view === current
          ? 'bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
          : 'text-gray-500 hover:text-gray-800 dark:text-gray-400 dark:hover:text-gray-200'
      ]"
      @click="select(view)"
    >
      {{ t(`admin.accounts.quotaWindowHistory.views.${view}`) }}
    </button>
  </div>
</template>

<script setup lang="ts">
/* ==========================================================================
 * 周期明细页视图切换：按账号 / 按模型汇总
 * --------------------------------------------------------------------------
 * 视图写在 URL 的 ?view= 上（路由即状态），切换走 push，浏览器后退可回到上一视图。
 * ========================================================================== */
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'

import { QUOTA_WINDOW_VIEWS, quotaWindowViewRoute, type QuotaWindowView } from '../entry'

const props = defineProps<{ current: QuotaWindowView }>()

const { t } = useI18n()
const router = useRouter()

function select(view: QuotaWindowView): void {
  if (view !== props.current) void router.push(quotaWindowViewRoute(view))
}
</script>
