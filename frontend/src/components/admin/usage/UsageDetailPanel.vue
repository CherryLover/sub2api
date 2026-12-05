<template>
  <div
    data-test="usage-detail-panel"
    class="sticky left-0 m-3 flex max-w-6xl flex-col gap-3 rounded-xl border border-gray-200 bg-gray-50/70 p-4 dark:border-dark-700 dark:bg-dark-900/80 sm:mx-4"
  >
    <!-- 1. 请求与上下文元信息 -->
    <section
      data-test="usage-detail-metadata"
      class="rounded-lg border border-gray-200 bg-white p-3.5 dark:border-dark-700 dark:bg-dark-900"
    >
      <div class="mb-2.5 flex flex-wrap items-center justify-between gap-2">
        <h4 class="text-xs font-semibold uppercase tracking-wide text-gray-600 dark:text-gray-300">
          {{ t('usage.detail.metadataTitle') }}
        </h4>
        <span
          v-if="isCompact"
          data-test="usage-detail-compact-badge"
          class="inline-flex items-center rounded px-1.5 py-0.5 text-[11px] font-medium bg-fuchsia-100 text-fuchsia-700 ring-1 ring-inset ring-fuchsia-200 dark:bg-fuchsia-500/20 dark:text-fuchsia-300 dark:ring-fuchsia-500/30"
        >
          {{ t('usage.compactBadge') }}
        </span>
      </div>

      <div
        v-if="!meta"
        data-test="usage-detail-metadata-empty"
        class="mb-3 rounded-md border border-dashed border-gray-200 bg-gray-50 px-3 py-2 text-xs text-gray-500 dark:border-dark-700 dark:bg-dark-800/60 dark:text-gray-400"
      >
        {{ t('usage.detail.metadataEmpty') }}
      </div>

      <dl
        v-else
        class="mb-3 grid grid-cols-2 gap-x-4 gap-y-2 text-xs sm:grid-cols-3 lg:grid-cols-4"
      >
        <div>
          <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.compactStatus') }}</dt>
          <dd class="mt-0.5 font-medium text-gray-900 dark:text-white">
            {{ isCompact ? t('usage.detail.compactYes') : t('usage.detail.compactNo') }}
          </dd>
        </div>
        <div v-if="isCompact || meta.compact_mode">
          <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.compactMode') }}</dt>
          <dd class="mt-0.5 font-mono font-medium text-gray-900 dark:text-white">
            {{ meta.compact_mode || '-' }}
          </dd>
        </div>
        <div v-if="meta.compact_session_key">
          <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.compactSessionKey') }}</dt>
          <dd class="mt-0.5 break-all font-mono font-medium text-gray-900 dark:text-white">
            {{ meta.compact_session_key }}
          </dd>
        </div>
        <div v-if="isCompact || meta.pre_compact_context_bytes > 0 || meta.post_compact_context_bytes > 0">
          <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.compactContextBytes') }}</dt>
          <dd class="mt-0.5 font-medium tabular-nums text-gray-900 dark:text-white">
            {{ formatBytes(meta.pre_compact_context_bytes) }} → {{ formatBytes(meta.post_compact_context_bytes) }}
          </dd>
        </div>
        <div>
          <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.messageCount') }}</dt>
          <dd class="mt-0.5 font-medium tabular-nums text-gray-900 dark:text-white">
            {{ (meta.message_count ?? 0).toLocaleString() }}
          </dd>
        </div>
        <div>
          <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.systemChars') }}</dt>
          <dd class="mt-0.5 font-medium tabular-nums text-gray-900 dark:text-white">
            {{ t('usage.detail.charsUnit', { count: (meta.system_chars ?? 0).toLocaleString() }) }}
          </dd>
        </div>
        <div>
          <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.toolsSummary') }}</dt>
          <dd class="mt-0.5 font-medium tabular-nums text-gray-900 dark:text-white">
            {{ t('usage.detail.toolsUnit', { count: (meta.tools_count ?? 0).toLocaleString() }) }} /
            {{ t('usage.detail.charsUnit', { count: (meta.tools_chars ?? 0).toLocaleString() }) }}
          </dd>
        </div>
        <div>
          <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.requestBodyBytes') }}</dt>
          <dd class="mt-0.5 font-medium tabular-nums text-gray-900 dark:text-white">
            {{ formatBytes(meta.request_body_bytes) }}
          </dd>
        </div>
      </dl>

      <!-- 基础链路信息（无论是否有 7 天内元信息均展示） -->
      <dl class="grid grid-cols-1 gap-x-4 gap-y-2 border-t border-gray-100 pt-2.5 text-xs dark:border-dark-800 sm:grid-cols-2 lg:grid-cols-4">
        <div>
          <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.inboundEndpoint') }}</dt>
          <dd class="mt-0.5 break-all font-mono text-gray-800 dark:text-gray-200">
            {{ row.inbound_endpoint?.trim() || '-' }}
          </dd>
        </div>
        <div v-if="showUpstreamEndpoint">
          <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.upstreamEndpoint') }}</dt>
          <dd class="mt-0.5 break-all font-mono text-gray-800 dark:text-gray-200">
            {{ row.upstream_endpoint?.trim() || '-' }}
          </dd>
        </div>
        <div>
          <dt class="text-gray-500 dark:text-gray-400">{{ t('usage.detail.sessionId') }}</dt>
          <dd class="mt-0.5 break-all font-mono text-gray-800 dark:text-gray-200">
            {{ row.session_id?.trim() || '-' }}
          </dd>
        </div>
        <div>
          <dt class="text-gray-500 dark:text-gray-400">{{ t('admin.usage.requestId') }}</dt>
          <dd class="mt-0.5 break-all font-mono text-gray-800 dark:text-gray-200">
            {{ row.request_id || '-' }}
          </dd>
        </div>
      </dl>
    </section>

    <!-- 2. 提示词摘要 -->
    <section
      v-if="promptPreview"
      data-test="usage-detail-prompt"
      class="rounded-lg border border-gray-200 bg-white p-3.5 dark:border-dark-700 dark:bg-dark-900"
    >
      <h4 class="mb-2 text-xs font-semibold uppercase tracking-wide text-gray-600 dark:text-gray-300">
        {{ t('usage.detail.promptPreviewTitle') }}
      </h4>
      <pre class="max-h-48 overflow-auto whitespace-pre-wrap break-words rounded-md bg-gray-50 p-3 font-mono text-xs leading-relaxed text-gray-800 dark:bg-dark-800 dark:text-gray-200">{{ promptPreview }}</pre>
    </section>

    <!-- 3. Token 与费用含义拆解 -->
    <section
      data-test="usage-detail-tokens-cost"
      class="rounded-lg border border-gray-200 bg-white p-3.5 dark:border-dark-700 dark:bg-dark-900"
    >
      <h4 class="mb-2.5 text-xs font-semibold uppercase tracking-wide text-gray-600 dark:text-gray-300">
        {{ t('usage.detail.tokenCostTitle') }}
      </h4>
      <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
        <!-- Token 明细 -->
        <div class="rounded-md bg-gray-50/80 p-3 text-xs dark:bg-dark-800/60">
          <div class="mb-2 font-semibold text-gray-700 dark:text-gray-200">
            {{ t('usage.detail.tokenSection') }}
          </div>
          <div class="space-y-1.5">
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.usage.inputTokens') }}</span>
              <span class="font-medium tabular-nums text-gray-900 dark:text-white">{{ inputTokens.toLocaleString() }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.usage.outputTokens') }}</span>
              <span class="font-medium tabular-nums text-gray-900 dark:text-white">{{ outputTokens.toLocaleString() }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.usage.cacheReadTokens') }}</span>
              <span class="font-medium tabular-nums text-sky-600 dark:text-sky-400">{{ cacheReadTokens.toLocaleString() }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.usage.cacheCreationTokens') }}</span>
              <span class="font-medium tabular-nums text-amber-600 dark:text-amber-400">{{ cacheCreationTokens.toLocaleString() }}</span>
            </div>
            <template v-if="cacheCreation5mTokens > 0 || cacheCreation1hTokens > 0">
              <div class="flex items-center justify-between gap-4 pl-3 text-[11px]">
                <span class="text-gray-400 dark:text-gray-500">{{ t('usage.detail.cacheCreation5m') }}</span>
                <span class="tabular-nums text-gray-700 dark:text-gray-300">{{ cacheCreation5mTokens.toLocaleString() }}</span>
              </div>
              <div class="flex items-center justify-between gap-4 pl-3 text-[11px]">
                <span class="text-gray-400 dark:text-gray-500">{{ t('usage.detail.cacheCreation1h') }}</span>
                <span class="tabular-nums text-gray-700 dark:text-gray-300">{{ cacheCreation1hTokens.toLocaleString() }}</span>
              </div>
            </template>
            <div class="flex items-center justify-between gap-4 border-t border-gray-200 pt-1.5 dark:border-dark-700">
              <span class="font-medium text-gray-700 dark:text-gray-200">{{ t('usage.totalTokens') }}</span>
              <span class="font-semibold tabular-nums text-primary-600 dark:text-primary-400">{{ totalTokens.toLocaleString() }}</span>
            </div>
          </div>
        </div>

        <!-- 费用明细 -->
        <div class="rounded-md bg-gray-50/80 p-3 text-xs dark:bg-dark-800/60">
          <div class="mb-2 font-semibold text-gray-700 dark:text-gray-200">
            {{ t('usage.detail.costSection') }}
          </div>
          <div class="space-y-1.5">
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.usage.inputCost') }}</span>
              <span class="font-medium tabular-nums text-gray-900 dark:text-white">${{ formatCost(row.input_cost) }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.usage.outputCost') }}</span>
              <span class="font-medium tabular-nums text-gray-900 dark:text-white">${{ formatCost(row.output_cost) }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.usage.cacheReadCost') }}</span>
              <span class="font-medium tabular-nums text-gray-900 dark:text-white">${{ formatCost(row.cache_read_cost) }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="text-gray-500 dark:text-gray-400">{{ t('admin.usage.cacheCreationCost') }}</span>
              <span class="font-medium tabular-nums text-gray-900 dark:text-white">${{ formatCost(row.cache_creation_cost) }}</span>
            </div>
            <div class="flex items-center justify-between gap-4 border-t border-gray-200 pt-1.5 dark:border-dark-700">
              <span class="text-gray-500 dark:text-gray-400">{{ t('usage.original') }}</span>
              <span class="font-medium tabular-nums text-gray-900 dark:text-white">${{ formatCost(row.total_cost) }}</span>
            </div>
            <div class="flex items-center justify-between gap-4">
              <span class="font-medium text-gray-700 dark:text-gray-200">
                {{ t('usage.userBilled') }}
                <span class="ml-1 text-[11px] font-normal text-gray-400">({{ formatMultiplier(row.rate_multiplier || 1) }}x)</span>
              </span>
              <span class="font-semibold tabular-nums text-green-600 dark:text-green-400">${{ formatCost(row.actual_cost) }}</span>
            </div>
            <div v-if="showAccountBilling" class="flex items-center justify-between gap-4">
              <span class="font-medium text-gray-700 dark:text-gray-200">
                {{ t('usage.accountBilled') }}
                <span class="ml-1 text-[11px] font-normal text-gray-400">({{ formatMultiplier(row.account_rate_multiplier ?? 1) }}x)</span>
              </span>
              <span class="font-semibold tabular-nums text-orange-600 dark:text-orange-400">${{ formatCost(accountCost) }}</span>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- 4. 路由链路（存在 routing_info 时内嵌渲染 RoutingInfoPanel） -->
    <section v-if="row.routing_info" data-test="usage-detail-routing">
      <div class="mb-1.5 px-1 text-xs font-semibold uppercase tracking-wide text-gray-600 dark:text-gray-300">
        {{ t('usage.detail.routingTitle') }}
      </div>
      <RoutingInfoPanel :info="row.routing_info" :row="row" class="!m-0 !max-w-none" />
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AdminUsageLog } from '@/types'
import { formatMultiplier } from '@/utils/formatters'
import RoutingInfoPanel from './RoutingInfoPanel.vue'

interface Props {
  row: AdminUsageLog
  showAccountBilling?: boolean
  showUpstreamEndpoint?: boolean
}

const props = withDefaults(defineProps<Props>(), {
  showAccountBilling: true,
  showUpstreamEndpoint: true,
})

const { t } = useI18n()

const meta = computed(() => props.row.request_metadata ?? null)

const isCompact = computed(() =>
  Boolean(meta.value?.is_compact) || Boolean(props.row.inbound_endpoint?.toLowerCase().includes('/compact'))
)

const promptPreview = computed(() => meta.value?.prompt_preview?.trim() || '')

const inputTokens = computed(() => props.row.input_tokens || 0)
const outputTokens = computed(() => props.row.output_tokens || 0)
const cacheReadTokens = computed(() => props.row.cache_read_tokens || 0)
const cacheCreationTokens = computed(() => props.row.cache_creation_tokens || 0)
const cacheCreation5mTokens = computed(() => props.row.cache_creation_5m_tokens || 0)
const cacheCreation1hTokens = computed(() => props.row.cache_creation_1h_tokens || 0)
const totalTokens = computed(
  () => inputTokens.value + outputTokens.value + cacheReadTokens.value + cacheCreationTokens.value
)

const accountCost = computed(() => {
  const base = props.row.account_stats_cost != null ? props.row.account_stats_cost : (props.row.total_cost ?? 0)
  const result = base * (props.row.account_rate_multiplier ?? 1)
  return Number.isNaN(result) ? 0 : result
})

function formatCost(value: number | null | undefined): string {
  const n = typeof value === 'number' && !Number.isNaN(value) ? value : 0
  return n.toFixed(6)
}

function formatBytes(bytes: number | null | undefined): string {
  if (bytes == null || Number.isNaN(bytes) || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}
</script>
