<template>
  <section
    data-test="trend-card"
    class="rounded-2xl bg-white p-4 shadow-sm ring-1 ring-gray-900/5 dark:bg-dark-800 dark:ring-dark-700 sm:p-5"
  >
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0">
        <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('admin.accounts.quotaWindowHistory.trend.title') }}
        </h2>
        <p class="mt-1 text-[11px] leading-5 text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.quotaWindowHistory.trend.formula', { min: FULL_EQUIVALENT_MIN_UTILIZATION }) }}
        </p>
      </div>
      <div
        v-if="drift"
        data-test="drift-summary"
        :data-shrinking="drift.isShrinking ? 'true' : 'false'"
        :class="[
          'flex flex-wrap items-center gap-x-4 gap-y-1 rounded-xl px-3 py-2 text-xs',
          drift.isShrinking
            ? 'bg-red-50 text-red-700 ring-1 ring-red-200 dark:bg-red-500/10 dark:text-red-300 dark:ring-red-500/30'
            : 'bg-gray-50 text-gray-600 ring-1 ring-gray-200 dark:bg-dark-700 dark:text-gray-300 dark:ring-dark-600'
        ]"
      >
        <span>
          {{ t('admin.accounts.quotaWindowHistory.trend.latestFull') }}
          <strong class="font-semibold">{{ formatCompactNumber(Math.round(drift.latest)) }}</strong>
        </span>
        <span>
          {{ t('admin.accounts.quotaWindowHistory.trend.baseline', { count: drift.sampleSize }) }}
          <strong class="font-semibold">{{ formatCompactNumber(Math.round(drift.baseline)) }}</strong>
        </span>
        <span data-test="drift-delta" class="font-semibold">
          {{ deltaText }}
          · {{ drift.isShrinking ? t('admin.accounts.quotaWindowHistory.trend.shrinking') : t('admin.accounts.quotaWindowHistory.trend.stable') }}
        </span>
      </div>
      <p v-else data-test="drift-insufficient" class="text-[11px] text-gray-400 dark:text-gray-500">
        {{ t('admin.accounts.quotaWindowHistory.trend.insufficient') }}
      </p>
    </div>

    <div class="mt-4 h-56 sm:h-64">
      <Line :data="chartData" :options="chartOptions" />
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  CategoryScale,
  Chart as ChartJS,
  Filler,
  Legend,
  LinearScale,
  LineElement,
  PointElement,
  Tooltip
} from 'chart.js'
import type { TooltipItem } from 'chart.js'
import { Line } from 'vue-chartjs'

import type { QuotaWindowType } from '@/types'
import { formatCompactNumber, formatDate } from '@/utils/format'
import {
  FULL_EQUIVALENT_MIN_UTILIZATION,
  formatUtilization,
  summarizeFullEquivalentDrift,
  type QuotaWindowTrendPoint
} from '../quotaWindowHistory'

ChartJS.register(CategoryScale, LinearScale, PointElement, LineElement, Tooltip, Legend, Filler)

const props = defineProps<{
  points: QuotaWindowTrendPoint[]
  windowType: QuotaWindowType
}>()

const { t } = useI18n()

const COLORS = {
  full: '#0d9488',
  tokens: '#94a3b8',
  requests: '#f59e0b'
}

const drift = computed(() => summarizeFullEquivalentDrift(props.points))

const deltaText = computed(() => {
  if (!drift.value) return ''
  const pct = drift.value.deltaRatio * 100
  return `${pct > 0 ? '+' : ''}${pct.toFixed(1)}%`
})

const isDark = computed(() => document.documentElement.classList.contains('dark'))
const axisColor = computed(() => (isDark.value ? '#9ca3af' : '#6b7280'))
const gridColor = computed(() => (isDark.value ? '#374151' : '#e5e7eb'))

function formatPointLabel(point: QuotaWindowTrendPoint): string {
  const options: Intl.DateTimeFormatOptions =
    props.windowType === '5h'
      ? { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false }
      : { month: '2-digit', day: '2-digit' }
  const label = formatDate(point.windowEnd, options)
  return point.isActive ? `${label}*` : label
}

const chartData = computed(() => ({
  labels: props.points.map(formatPointLabel),
  datasets: [
    {
      label: t('admin.accounts.quotaWindowHistory.trend.fullTokens'),
      data: props.points.map((p) => p.fullTokens),
      borderColor: COLORS.full,
      backgroundColor: `${COLORS.full}22`,
      borderWidth: 2.5,
      fill: true,
      tension: 0.3,
      spanGaps: true,
      yAxisID: 'y'
    },
    {
      label: t('admin.accounts.quotaWindowHistory.trend.actualTokens'),
      data: props.points.map((p) => p.tokens),
      borderColor: COLORS.tokens,
      backgroundColor: 'transparent',
      borderWidth: 1.5,
      tension: 0.3,
      yAxisID: 'y'
    },
    {
      label: t('admin.accounts.quotaWindowHistory.trend.requests'),
      data: props.points.map((p) => p.requests),
      borderColor: COLORS.requests,
      backgroundColor: 'transparent',
      borderDash: [5, 4],
      borderWidth: 1.5,
      tension: 0.3,
      yAxisID: 'yRequests'
    }
  ]
}))

function tooltipFooter(items: TooltipItem<'line'>[]): string {
  const point = props.points[items[0]?.dataIndex ?? -1]
  if (!point) return ''
  return `${t('admin.accounts.quotaWindowHistory.trend.peak')}: ${formatUtilization(point.peakUtilization)}`
}

function tooltipLabel(item: TooltipItem<'line'>): string {
  const raw = item.raw
  const value = typeof raw === 'number' ? formatCompactNumber(Math.round(raw)) : '-'
  return `${item.dataset.label ?? ''}: ${value}`
}

const chartOptions = computed(() => ({
  responsive: true,
  maintainAspectRatio: false,
  interaction: { intersect: false, mode: 'index' as const },
  plugins: {
    legend: {
      position: 'top' as const,
      labels: { color: axisColor.value, usePointStyle: true, pointStyle: 'circle' as const, padding: 12, font: { size: 11 } }
    },
    tooltip: { callbacks: { label: tooltipLabel, footer: tooltipFooter } }
  },
  scales: {
    x: { grid: { color: gridColor.value }, ticks: { color: axisColor.value, font: { size: 10 }, maxRotation: 0, autoSkip: true } },
    y: {
      beginAtZero: true,
      grid: { color: gridColor.value },
      ticks: { color: axisColor.value, font: { size: 10 }, callback: (value: string | number) => formatCompactNumber(Number(value)) }
    },
    yRequests: {
      position: 'right' as const,
      beginAtZero: true,
      grid: { drawOnChartArea: false },
      ticks: { color: COLORS.requests, font: { size: 10 }, callback: (value: string | number) => formatCompactNumber(Number(value)) }
    }
  }
}))
</script>
