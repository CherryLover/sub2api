<template>
  <div data-test="error-diagnosis" class="sticky left-0 m-3 max-w-6xl space-y-3 sm:mx-4">
    <ErrorAttributionCard :attribution="attribution" :request-id="log.request_id || log.client_request_id" />

    <p v-if="state === 'loading'" data-test="diagnosis-loading" class="text-xs text-gray-500 dark:text-gray-400">
      {{ t('admin.ops.errorDiagnosis.detail.loading') }}
    </p>
    <p
      v-else-if="state === 'error'"
      data-test="diagnosis-error"
      class="flex flex-wrap items-center gap-2 rounded-lg bg-red-50 px-3 py-2 text-xs text-red-700 dark:bg-red-900/20 dark:text-red-300"
    >
      {{ t('admin.ops.errorDiagnosis.detail.failed') }}
      <button
        type="button"
        data-test="diagnosis-retry"
        class="rounded border border-red-300 bg-white px-2 py-0.5 font-medium hover:border-red-500 dark:border-red-700 dark:bg-dark-900"
        @click="load(log.id)"
      >{{ t('admin.ops.errorDiagnosis.detail.retry') }}</button>
    </p>

    <RoutingDiagnosisPanel
      :diagnosis="source.routing_diagnosis"
      :status-code="log.status_code"
      :pending="state === 'loading'"
    />
  </div>
</template>

<script lang="ts">
// ============================================================================
//  错误请求行内展开
//  ----------------------------------------------------------------------------
//  列表接口只给轻量字段（无 group_accounts / raw_response），完整数据只在详情接口。
//  展开即拉详情：加载中 / 失败时用列表行降级展示；结果按 id 缓存，收起再展开不重复请求。
//  失败不进缓存，重试会重新发请求。
// ============================================================================
import type { OpsErrorDetail } from '@/api/admin/ops'

const detailCache = new Map<number, Promise<OpsErrorDetail>>()

function fetchDetail(id: number, request: (id: number) => Promise<OpsErrorDetail>): Promise<OpsErrorDetail> {
  const cached = detailCache.get(id)
  if (cached) return cached
  const pending = request(id)
  detailCache.set(id, pending)
  pending.catch(() => detailCache.delete(id))
  return pending
}
</script>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getRequestErrorDetail, type OpsErrorLog } from '@/api/admin/ops'
import { resolveAttribution, type AttributionSource } from '@/utils/errorDiagnosis'
import ErrorAttributionCard from './ErrorAttributionCard.vue'
import RoutingDiagnosisPanel from './RoutingDiagnosisPanel.vue'

const props = defineProps<{ log: OpsErrorLog }>()
const { t } = useI18n()

const detail = ref<OpsErrorDetail | null>(null)
const state = ref<'idle' | 'loading' | 'ready' | 'error'>('idle')

async function load(id: number) {
  detail.value = null
  if (!id) {
    state.value = 'idle'
    return
  }
  state.value = 'loading'
  try {
    const d = await fetchDetail(id, getRequestErrorDetail)
    if (props.log.id !== id) return
    detail.value = d
    state.value = 'ready'
  } catch {
    if (props.log.id === id) state.value = 'error'
  }
}

watch(() => props.log.id, load, { immediate: true })

// 详情到手前用列表行降级展示，到手后逐字段覆盖
const source = computed<AttributionSource>(() => (detail.value ? { ...props.log, ...detail.value } : props.log))

// 归因区固定在顶部：所有错误类型同一结构，后端缺字段时就地推断
const attribution = computed(() => resolveAttribution(source.value))
</script>
