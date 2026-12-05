<template>
  <div
    ref="triggerRef"
    class="cursor-default"
    @mouseenter="showTooltip"
    @mouseleave="hideTooltip"
    @focusin="showTooltip"
    @focusout="hideTooltip"
  >
    <!-- Window stats row (above progress bar) -->
    <div
      v-if="windowStats && (windowStats.requests > 0 || windowStats.tokens > 0)"
      class="mb-0.5 flex items-center"
    >
      <div class="flex items-center gap-1.5 text-[9px] text-gray-500 dark:text-gray-400">
        <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800">
          {{ formatRequests }} req
        </span>
        <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800">
          {{ formatTokens }}
        </span>
        <span class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800" :title="t('usage.accountBilled')">
          A ${{ formatAccountCost }}
        </span>
        <span
          v-if="windowStats?.user_cost != null"
          class="rounded bg-gray-100 px-1.5 py-0.5 dark:bg-gray-800"
          :title="t('usage.userBilled')"
        >
          U ${{ formatUserCost }}
        </span>
      </div>
    </div>

    <!-- Progress bar row -->
    <div class="flex items-center gap-1">
      <!-- Label badge (fixed width for alignment) -->
      <span
        :class="['w-[32px] shrink-0 rounded px-1 text-center text-[10px] font-medium', labelClass]"
      >
        {{ label }}
      </span>

      <!-- Progress bar container -->
      <div class="h-1.5 w-8 shrink-0 overflow-hidden rounded-full bg-gray-200 dark:bg-gray-700">
        <div
          :class="['h-full transition-all duration-300', barClass]"
          :style="{ width: barWidth }"
        ></div>
      </div>

      <!-- Percentage -->
      <span :class="['w-[32px] shrink-0 text-right text-[10px] font-medium', textClass]">
        {{ displayPercent }}
      </span>

      <!-- Reset time -->
      <span v-if="shouldShowResetTime" class="shrink-0 text-[10px] text-gray-400">
        {{ formatResetTime }}
      </span>
    </div>

    <!-- Hover Tooltip (Teleport to body to avoid table overflow clipping) -->
    <Teleport to="body">
      <div
        v-if="tooltipVisible"
        data-testid="usage-progress-tooltip"
        role="tooltip"
        class="pointer-events-none fixed z-[9999] w-64 rounded-lg border border-gray-200 bg-white p-3 text-xs text-gray-700 shadow-xl dark:border-dark-600 dark:bg-dark-800 dark:text-gray-200"
        :style="tooltipStyle"
      >
        <!-- Header: Window label + utilization -->
        <div class="mb-2 flex items-center justify-between gap-2 border-b border-gray-100 pb-1.5 dark:border-dark-700">
          <div class="flex items-center gap-1.5">
            <span :class="['rounded px-1.5 py-0.5 text-[10px] font-semibold', labelClass]">
              {{ label }}
            </span>
            <span class="font-medium text-gray-900 dark:text-white">
              {{ remainingCapacity ? t('usage.remainingCapacityLabel') : t('usage.utilization') }}
            </span>
          </div>
          <span :class="['font-semibold tabular-nums', textClass]">
            {{ displayPercent }}
          </span>
        </div>

        <div class="space-y-1.5 text-[11px]">
          <!-- Reset time -->
          <div v-if="shouldShowResetTime" class="flex items-center justify-between gap-2">
            <span class="text-gray-500 dark:text-gray-400">{{ t('usage.resetsAt') }}</span>
            <span class="text-right font-medium tabular-nums text-gray-900 dark:text-gray-100">
              {{ formatResetTime }}
              <span v-if="formattedResetsAtExact" class="ml-1 text-[10px] font-normal text-gray-400 dark:text-gray-500">
                ({{ formattedResetsAtExact }})
              </span>
            </span>
          </div>

          <!-- Window time range -->
          <div v-if="formattedWindowRange" class="flex items-center justify-between gap-2">
            <span class="shrink-0 text-gray-500 dark:text-gray-400">{{ t('usage.windowRange') }}</span>
            <span class="text-right font-medium tabular-nums text-gray-900 dark:text-gray-100">
              {{ formattedWindowRange }}
            </span>
          </div>

          <!-- Detailed WindowStats (shown even when requests === 0) -->
          <template v-if="windowStats">
            <div class="my-1 border-t border-gray-100 pt-1.5 dark:border-dark-700">
              <!-- Exact requests -->
              <div class="flex items-center justify-between gap-2">
                <span class="text-gray-500 dark:text-gray-400">{{ t('usage.windowRequests') }}</span>
                <span
                  data-testid="usage-tooltip-requests"
                  class="font-semibold tabular-nums text-gray-900 dark:text-white"
                >
                  {{ windowStats.requests.toLocaleString() }}
                </span>
              </div>

              <!-- Total tokens -->
              <div class="mt-1 flex items-center justify-between gap-2">
                <span class="text-gray-500 dark:text-gray-400">{{ t('usage.totalTokens') }}</span>
                <span
                  data-testid="usage-tooltip-tokens"
                  class="font-medium tabular-nums text-gray-900 dark:text-gray-100"
                >
                  {{ windowStats.tokens.toLocaleString() }}
                </span>
              </div>

              <!-- Token breakdown (shown when any breakdown field has value) -->
              <div
                v-if="hasTokenBreakdown"
                data-testid="usage-tooltip-token-breakdown"
                class="mt-1.5 grid grid-cols-2 gap-x-3 gap-y-1 rounded bg-gray-50 px-2 py-1.5 text-[10px] dark:bg-dark-700/70"
              >
                <div class="flex items-center justify-between gap-1">
                  <span class="text-gray-500 dark:text-gray-400">{{ t('usage.inputTokensShort') }}</span>
                  <span class="font-medium tabular-nums text-gray-800 dark:text-gray-200">
                    {{ formatBreakdownToken(windowStats.input_tokens) }}
                  </span>
                </div>
                <div class="flex items-center justify-between gap-1">
                  <span class="text-gray-500 dark:text-gray-400">{{ t('usage.outputTokensShort') }}</span>
                  <span class="font-medium tabular-nums text-gray-800 dark:text-gray-200">
                    {{ formatBreakdownToken(windowStats.output_tokens) }}
                  </span>
                </div>
                <div class="flex items-center justify-between gap-1">
                  <span class="text-gray-500 dark:text-gray-400">{{ t('usage.cacheReadShort') }}</span>
                  <span class="font-medium tabular-nums text-gray-800 dark:text-gray-200">
                    {{ formatBreakdownToken(windowStats.cache_read_tokens) }}
                  </span>
                </div>
                <div class="flex items-center justify-between gap-1">
                  <span class="text-gray-500 dark:text-gray-400">{{ t('usage.cacheCreationShort') }}</span>
                  <span class="font-medium tabular-nums text-gray-800 dark:text-gray-200">
                    {{ formatBreakdownToken(windowStats.cache_creation_tokens) }}
                  </span>
                </div>
              </div>
            </div>

            <!-- Costs -->
            <div class="border-t border-gray-100 pt-1.5 dark:border-dark-700 space-y-1">
              <div class="flex items-center justify-between gap-2">
                <span class="text-gray-500 dark:text-gray-400">{{ t('usage.accountBilled') }}</span>
                <span class="font-medium tabular-nums text-emerald-600 dark:text-emerald-400">
                  ${{ formatDetailedCost(windowStats.cost) }}
                </span>
              </div>
              <div
                v-if="windowStats.user_cost != null"
                class="flex items-center justify-between gap-2"
              >
                <span class="text-gray-500 dark:text-gray-400">{{ t('usage.userBilled') }}</span>
                <span class="font-medium tabular-nums text-gray-900 dark:text-gray-100">
                  ${{ formatDetailedCost(windowStats.user_cost) }}
                </span>
              </div>
            </div>
          </template>
        </div>
      </div>
    </Teleport>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useIntervalFn } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import type { WindowStats } from '@/types'
import { formatCompactNumber } from '@/utils/format'

const props = defineProps<{
  label: string
  utilization: number // Percentage (0-100+)
  resetsAt?: string | null
  color: 'indigo' | 'emerald' | 'purple' | 'amber'
  windowStats?: WindowStats | null
  showNowWhenIdle?: boolean
  remainingCapacity?: boolean
}>()

const { t } = useI18n()

const triggerRef = ref<HTMLElement | null>(null)
const tooltipVisible = ref(false)
const tooltipPosition = ref<{ top?: string; bottom?: string; left: string }>({
  top: '0px',
  left: '0px'
})

const TOOLTIP_WIDTH = 256
const TOOLTIP_ESTIMATED_HEIGHT = 220

const updateTooltipPosition = () => {
  if (!triggerRef.value) return
  const rect = triggerRef.value.getBoundingClientRect()
  const viewportWidth = window.innerWidth || 1024
  const viewportHeight = window.innerHeight || 768

  let left = rect.left
  if (left + TOOLTIP_WIDTH > viewportWidth - 8) {
    left = Math.max(8, viewportWidth - TOOLTIP_WIDTH - 8)
  }
  if (left < 8) left = 8

  const spaceBelow = viewportHeight - rect.bottom
  const spaceAbove = rect.top

  if (spaceBelow < TOOLTIP_ESTIMATED_HEIGHT && spaceAbove > spaceBelow) {
    tooltipPosition.value = {
      bottom: `${Math.max(8, viewportHeight - rect.top + 6)}px`,
      left: `${left}px`
    }
  } else {
    tooltipPosition.value = {
      top: `${Math.max(8, rect.bottom + 6)}px`,
      left: `${left}px`
    }
  }
}

const handleViewportChange = () => {
  if (tooltipVisible.value) {
    tooltipVisible.value = false
  }
}

const showTooltip = () => {
  updateTooltipPosition()
  tooltipVisible.value = true
  window.addEventListener('scroll', handleViewportChange, true)
  window.addEventListener('resize', handleViewportChange)
}

const hideTooltip = () => {
  tooltipVisible.value = false
  window.removeEventListener('scroll', handleViewportChange, true)
  window.removeEventListener('resize', handleViewportChange)
}

onBeforeUnmount(() => {
  window.removeEventListener('scroll', handleViewportChange, true)
  window.removeEventListener('resize', handleViewportChange)
})

const tooltipStyle = computed(() => tooltipPosition.value)

// Reactive clock for countdown — only runs when a reset time is shown,
// to avoid creating many idle timers across large account lists.
const now = ref(new Date())
const { pause: pauseClock, resume: resumeClock } = useIntervalFn(
  () => {
    now.value = new Date()
  },
  60_000,
  { immediate: false },
)
if (props.resetsAt) resumeClock()
watch(
  () => props.resetsAt,
  (val) => {
    if (val) {
      now.value = new Date()
      resumeClock()
    } else {
      pauseClock()
    }
  },
)

// Label background colors
const labelClass = computed(() => {
  const colors = {
    indigo: 'bg-indigo-100 text-indigo-700 dark:bg-indigo-900/40 dark:text-indigo-300',
    emerald: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300',
    purple: 'bg-purple-100 text-purple-700 dark:bg-purple-900/40 dark:text-purple-300',
    amber: 'bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-300'
  }
  return colors[props.color]
})

// Progress bar color based on utilization
const barClass = computed(() => {
  if (props.remainingCapacity) {
    if (props.utilization <= 20) {
      return 'bg-red-500'
    } else if (props.utilization <= 50) {
      return 'bg-amber-500'
    }
    return 'bg-green-500'
  }
  if (props.utilization >= 100) {
    return 'bg-red-500'
  } else if (props.utilization >= 80) {
    return 'bg-amber-500'
  } else {
    return 'bg-green-500'
  }
})

// Text color based on utilization
const textClass = computed(() => {
  if (props.remainingCapacity) {
    if (props.utilization <= 20) {
      return 'text-red-600 dark:text-red-400'
    } else if (props.utilization <= 50) {
      return 'text-amber-600 dark:text-amber-400'
    }
    return 'text-gray-600 dark:text-gray-400'
  }
  if (props.utilization >= 100) {
    return 'text-red-600 dark:text-red-400'
  } else if (props.utilization >= 80) {
    return 'text-amber-600 dark:text-amber-400'
  } else {
    return 'text-gray-600 dark:text-gray-400'
  }
})

// Bar width (capped at 100%)
const barWidth = computed(() => {
  return `${Math.min(Math.max(props.utilization, 0), 100)}%`
})

// Display percentage (cap at 999% for readability)
const displayPercent = computed(() => {
  const percent = Math.round(
    props.remainingCapacity
      ? Math.min(Math.max(props.utilization, 0), 100)
      : props.utilization
  )
  return percent > 999 ? '>999%' : `${percent}%`
})

const shouldShowResetTime = computed(() => {
  if (props.resetsAt) return true
  return Boolean(props.showNowWhenIdle && props.utilization <= 0)
})

// Format reset time
const formatResetTime = computed(() => {
  // For rolling windows, when utilization is 0%, treat as immediately available.
  if (props.showNowWhenIdle && props.utilization <= 0) {
    return t('usage.resetNow')
  }

  if (!props.resetsAt) return '-'

  const date = new Date(props.resetsAt)
  const diffMs = date.getTime() - now.value.getTime()

  // resetsAt 已过期：utilization>0 说明后端窗口数据还没刷新（active poll 没回写），
  // 显示「待刷新」以区别于真正可用的「现在」。
  if (diffMs <= 0) {
    return props.utilization > 0 ? t('usage.resetPending') : t('usage.resetNow')
  }

  const diffHours = Math.floor(diffMs / (1000 * 60 * 60))
  const diffMins = Math.floor((diffMs % (1000 * 60 * 60)) / (1000 * 60))

  if (diffHours >= 24) {
    const days = Math.floor(diffHours / 24)
    return `${days}d ${diffHours % 24}h`
  } else if (diffHours > 0) {
    return `${diffHours}h ${diffMins}m`
  } else {
    return `${diffMins}m`
  }
})

// Window stats formatters
const formatRequests = computed(() => {
  if (!props.windowStats) return ''
  return formatCompactNumber(props.windowStats.requests, { allowBillions: false })
})

const formatTokens = computed(() => {
  if (!props.windowStats) return ''
  return formatCompactNumber(props.windowStats.tokens)
})

const formatAccountCost = computed(() => {
  if (!props.windowStats) return '0.00'
  return props.windowStats.cost.toFixed(2)
})

const formatUserCost = computed(() => {
  if (!props.windowStats || props.windowStats.user_cost == null) return '0.00'
  return props.windowStats.user_cost.toFixed(2)
})

const formatShortDateTime = (iso?: string | null): string => {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const month = String(d.getMonth() + 1).padStart(2, '0')
  const day = String(d.getDate()).padStart(2, '0')
  const hours = String(d.getHours()).padStart(2, '0')
  const mins = String(d.getMinutes()).padStart(2, '0')
  return `${month}-${day} ${hours}:${mins}`
}

const formattedResetsAtExact = computed(() => {
  if (!props.resetsAt) return ''
  return formatShortDateTime(props.resetsAt)
})

const formattedWindowRange = computed(() => {
  const start = formatShortDateTime(props.windowStats?.window_start)
  const end = formatShortDateTime(props.windowStats?.window_end)
  if (start && end) return `${start} ~ ${end}`
  if (start) return `${start} ~`
  if (end) return `~ ${end}`
  return ''
})

const hasTokenBreakdown = computed(() => {
  const ws = props.windowStats
  if (!ws) return false
  return (
    (ws.input_tokens ?? 0) > 0 ||
    (ws.output_tokens ?? 0) > 0 ||
    (ws.cache_read_tokens ?? 0) > 0 ||
    (ws.cache_creation_tokens ?? 0) > 0
  )
})

const formatBreakdownToken = (value?: number): string => {
  if (!value) return '0'
  return formatCompactNumber(value)
}

const formatDetailedCost = (value: number): string => {
  if (!Number.isFinite(value)) return '0.00'
  if (value >= 1) return value.toFixed(2)
  if (value >= 0.01) return value.toFixed(3)
  return value.toFixed(4)
}

</script>
