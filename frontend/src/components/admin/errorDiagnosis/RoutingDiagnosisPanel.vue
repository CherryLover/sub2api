<template>
  <section
    data-test="routing-diagnosis"
    class="overflow-hidden rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-900"
  >
    <header class="flex flex-wrap items-baseline gap-x-2 gap-y-1 border-b border-gray-200 bg-gray-50 px-4 py-2.5 text-xs dark:border-dark-700 dark:bg-dark-800">
      <b class="text-gray-900 dark:text-white">{{ t('admin.ops.errorDiagnosis.funnel.title') }}</b>
      <span v-if="diagnosis" data-test="routing-diagnosis-header" class="text-gray-600 dark:text-gray-300">{{ headerText }}</span>
    </header>

    <!-- 旧数据 / 非选号阶段错误：没有诊断 -->
    <div v-if="!diagnosis" data-test="routing-diagnosis-empty" class="px-4 py-3 text-sm text-gray-600 dark:text-gray-300">
      <span class="font-medium text-gray-900 dark:text-white">{{ t('admin.routing.noRecord') }}</span>
      <span class="ml-1">{{ t('admin.routing.noRecordHint') }}</span>
    </div>

    <div v-else class="space-y-4 p-4">
      <!-- 漏斗：分组总数 → 进池 → 可承接 → 尝试 → 结果 -->
      <ol data-test="routing-funnel" class="flex flex-wrap items-center gap-1.5 text-xs">
        <li v-for="(step, i) in funnelSteps" :key="step.key" class="flex items-center gap-1.5" :data-step="step.key">
          <span v-if="i > 0" aria-hidden="true" class="text-gray-400">→</span>
          <span
            class="rounded-md px-2.5 py-1 tabular-nums"
            :class="step.count === 0
              ? 'bg-red-50 text-red-700 dark:bg-red-900/30 dark:text-red-300'
              : 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-200'"
          >{{ step.label }}</span>
        </li>
        <li class="flex items-center gap-1.5" data-step="outcome">
          <span aria-hidden="true" class="text-gray-400">→</span>
          <span class="rounded-md bg-red-600 px-2.5 py-1 font-semibold text-white">{{ conclusionText }}</span>
        </li>
      </ol>

      <RoutingGroupAccountsTable
        v-if="rows.length > 0 || partial"
        :rows="rows"
        :model="diagnosis.model"
        :attempts="attempts"
        :now="now"
        :waiting="waiting"
        :partial="partial"
        :from-candidates="!pending && !partial && !hasGroupAccounts(diagnosis)"
      />

      <RoutingAttemptsTable v-if="attempts.length > 0" :attempts="attempts" :status-code="status" :now="now" />

      <!-- 怎么修 -->
      <div
        v-if="fixHint"
        class="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:bg-amber-900/20 dark:text-amber-200"
        data-test="routing-fix"
      >
        <span><b>{{ t('admin.routing.diagnosis.fixTitle') }}</b>{{ fixHint.text }}</span>
        <RouterLink
          :to="fixHint.action === 'groups' ? '/admin/groups' : '/admin/accounts'"
          class="font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300"
        >{{ fixHint.action === 'groups' ? t('admin.routing.diagnosis.goGroups') : t('admin.routing.diagnosis.goAccounts') }}</RouterLink>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useNow } from '@vueuse/core'
import type { RoutingDiagnosis } from '@/types'
import { diagnosisAttempts, diagnosisFixHint, formatRecoverTime } from '@/utils/routingLabels'
import { diagnosisSummary, gatewayWaiting, groupAccountRows, hasGroupAccounts, isPartialSnapshot } from '@/utils/errorDiagnosis'
import RoutingAttemptsTable from './RoutingAttemptsTable.vue'
import RoutingGroupAccountsTable from './RoutingGroupAccountsTable.vue'

interface Props {
  diagnosis: RoutingDiagnosis | null | undefined
  statusCode?: number
  /** 详情加载中：列表数据缺 group_accounts 属正常，先不提示「旧数据」 */
  pending?: boolean
}

const props = defineProps<Props>()
const { t } = useI18n()

const rows = computed(() => groupAccountRows(props.diagnosis))
const partial = computed(() => isPartialSnapshot(props.diagnosis))
const attempts = computed(() => diagnosisAttempts(props.diagnosis))
const counts = computed(() => diagnosisSummary(props.diagnosis, rows.value))
const waiting = computed(() => gatewayWaiting(props.diagnosis, rows.value))
// 两张表共用一个秒级时钟：冷却倒计时实时走
const clock = useNow({ interval: 1000 })
const now = computed(() => clock.value.getTime())
const status = computed(() => props.statusCode || 503)
const groupLabel = computed(() => props.diagnosis?.group_name || (props.diagnosis?.group_id ? `#${props.diagnosis.group_id}` : ''))

const funnelSteps = computed(() => {
  const c = counts.value
  return [
    { key: 'total', count: c.total, label: t('admin.ops.errorDiagnosis.funnel.total', { n: c.total }) },
    { key: 'inPool', count: c.inPool, label: t('admin.ops.errorDiagnosis.funnel.inPool', { n: c.inPool }) },
    { key: 'eligible', count: c.eligible, label: t('admin.ops.errorDiagnosis.funnel.eligible', { n: c.eligible }) },
    { key: 'tried', count: c.tried, label: t('admin.ops.errorDiagnosis.funnel.tried', { n: c.tried }) }
  ]
})

const headerText = computed(() => {
  // 部分快照省略了健康账号：明细为空不代表分组为空
  if (rows.value.length === 0 && !partial.value) {
    return t('admin.routing.diagnosis.emptyPool', { group: groupLabel.value || '-', status: status.value })
  }
  const method = t('admin.routing.methodShort.load_balance')
  const count = counts.value.total
  return groupLabel.value
    ? t('admin.routing.diagnosis.header', { group: groupLabel.value, method, count })
    : t('admin.routing.diagnosis.headerNoGroup', { method, count })
})

const conclusionText = computed(() =>
  attempts.value.length > 0
    ? t('admin.routing.diagnosis.conclusionTried', { status: status.value })
    : t('admin.routing.diagnosis.conclusionNone', { status: status.value })
)

const fixHint = computed(() => diagnosisFixHint(t, props.diagnosis, formatRecoverTime))
</script>
