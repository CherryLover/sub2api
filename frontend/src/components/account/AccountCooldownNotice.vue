<template>
  <!-- 整块可点：直达该账号的周期明细页（含完整「限流情况」表） -->
  <button
    v-if="rows.length > 0"
    type="button"
    data-test="cooldown-notice"
    :aria-label="t('admin.accounts.modelCooldown.notice.open', { n: rows.length })"
    :class="[
      'mt-1.5 block w-full max-w-[260px] cursor-pointer space-y-1 rounded-md border px-1.5 py-1 text-left text-[10px] leading-4',
      'border-amber-200 bg-amber-50/60 transition-colors dark:border-amber-800/50 dark:bg-amber-900/10',
      'hover:border-amber-400 hover:bg-amber-100/70 dark:hover:border-amber-600 dark:hover:bg-amber-900/30',
      'focus:outline-none focus-visible:ring-2 focus-visible:ring-amber-400 focus-visible:ring-offset-1'
    ]"
    @click.stop="openQuotaWindows"
  >
    <!-- 每个冷却中的模型一行：状态码 · 模型 · 剩余；次行：多久前 · 上游建议 vs 实际冷却 -->
    <span
      v-for="row in visibleRows"
      :key="row.model"
      data-test="throttle-row"
      :data-kind="row.kind"
      :title="row.title"
      class="block"
    >
      <span class="flex items-center gap-1">
        <span data-test="throttle-status" :class="['shrink-0 rounded px-1 font-semibold', KIND_BADGE[row.kind]]">
          {{ row.code }}
        </span>
        <span class="min-w-0 truncate font-medium text-gray-700 dark:text-gray-200">{{ row.model }}</span>
        <span
          data-test="throttle-state"
          class="ml-auto shrink-0 font-medium tabular-nums text-amber-700 dark:text-amber-300"
        >
          {{ row.state }}
        </span>
      </span>
      <span data-test="throttle-detail" class="block truncate text-gray-500 dark:text-gray-400">{{ row.detail }}</span>
    </span>

    <span v-if="hiddenCount > 0" data-test="throttle-more" class="block text-gray-400 dark:text-gray-500">
      {{ t('admin.accounts.modelCooldown.notice.more', { n: hiddenCount }) }}
    </span>
  </button>
</template>

<script setup lang="ts">
/* ==========================================================================
 * 账号列表「用量窗口」下方的冷却提示块
 * --------------------------------------------------------------------------
 * 只展示「此刻仍在冷却」的模型（utils/modelCooldown#listActiveThrottleEvents）；
 * 已恢复的不占位 —— 历史请点进周期明细页看「限流情况」表。
 * 每行：状态码徽标（429 琥珀 / 5xx 过载 玫红）· 模型 · 剩余
 *      次行：多久前 · 上游建议 vs 实际冷却（utils/cooldownText）
 * 最新在前，最多 VISIBLE_LIMIT 行，其余收成「+N」。
 * 共享心跳 useNowTick 驱动时间流逝：到期的行自动消失，全部到期整块消失；
 * 心跳随组件卸载自动退订，不泄漏定时器。
 * ========================================================================== */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useNowTick } from '@/composables/useNowTick'
import { quotaWindowRoute } from '@/features/quota-window-history/entry'
import type { Account } from '@/types'
import { formatRemaining } from '@/utils/cooldownTime'
import { cooldownSummary, cooldownWaitLabel } from '@/utils/cooldownText'
import {
  cooldownStatusCode,
  listActiveThrottleEvents,
  throttleKind,
  type ThrottleEvent,
  type ThrottleKind
} from '@/utils/modelCooldown'

const VISIBLE_LIMIT = 3

const KIND_BADGE: Record<ThrottleKind, string> = {
  rate_limit: 'bg-amber-200/80 text-amber-900 dark:bg-amber-800/50 dark:text-amber-200',
  overload: 'bg-rose-200/80 text-rose-900 dark:bg-rose-800/50 dark:text-rose-200',
  other: 'bg-gray-200 text-gray-700 dark:bg-dark-600 dark:text-gray-300'
}

const props = defineProps<{ account: Account }>()

const { t } = useI18n()
const router = useRouter()
const { now } = useNowTick()

/* ---------- 单行视图模型 ---------- */

function agoLabel(atMs: number): string {
  if (!Number.isFinite(atMs)) return ''
  return t('admin.accounts.modelCooldown.text.ago', { time: formatRemaining(now.value - atMs) })
}

function toRow(e: ThrottleEvent) {
  const code = cooldownStatusCode(e.record)
  return {
    model: e.model,
    kind: throttleKind(e.record),
    code: code !== null ? String(code) : e.record.reason || '—',
    state: t('admin.accounts.modelCooldown.notice.remaining', { time: formatRemaining(e.untilMs - now.value) }),
    detail: [agoLabel(e.atMs), cooldownWaitLabel(t, e.record)].filter(Boolean).join(' · '),
    title: [`${e.model} · ${cooldownSummary(t, e.record)}`, e.record.retry_after_source, e.record.message]
      .filter(Boolean)
      .join('\n')
  }
}

const rows = computed(() => listActiveThrottleEvents(props.account, now.value).map(toRow))
const visibleRows = computed(() => rows.value.slice(0, VISIBLE_LIMIT))
const hiddenCount = computed(() => Math.max(0, rows.value.length - VISIBLE_LIMIT))

function openQuotaWindows() {
  void router.push(quotaWindowRoute(props.account.id))
}
</script>
