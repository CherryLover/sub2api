<template>
  <div data-test="error-diagnosis" class="sticky left-0 m-3 max-w-6xl space-y-3 sm:mx-4">
    <ErrorAttributionCard :attribution="attribution" :request-id="log.request_id || log.client_request_id" />
    <RoutingDiagnosisPanel :diagnosis="log.routing_diagnosis" :status-code="log.status_code" />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { OpsErrorLog } from '@/api/admin/ops'
import { resolveAttribution } from '@/utils/errorDiagnosis'
import ErrorAttributionCard from './ErrorAttributionCard.vue'
import RoutingDiagnosisPanel from './RoutingDiagnosisPanel.vue'

const props = defineProps<{ log: OpsErrorLog }>()

// 归因区固定在顶部：所有错误类型同一结构，后端缺字段时就地推断
const attribution = computed(() => resolveAttribution(props.log))
</script>
