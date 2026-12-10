<template>
  <div
    v-if="events.length > 0"
    data-test="cooldown-notice"
    :data-state="anyActive ? 'active' : 'recovered'"
    :class="[
      'mt-1.5 max-w-[260px] space-y-1 rounded-md border px-1.5 py-1 text-[10px] leading-4',
      anyActive
        ? 'border-amber-200 bg-amber-50/60 dark:border-amber-800/50 dark:bg-amber-900/10'
        : 'border-gray-200 bg-gray-50 dark:border-dark-600 dark:bg-dark-800'
    ]"
  >
    <!-- 每个模型一行：状态码 · 模型 · 冷却剩余 / 已恢复；次行：多久前 · 上游建议 vs 实际冷却 -->
    <div
      v-for="row in visibleRows"
      :key="row.model"
      data-test="throttle-row"
      :data-kind="row.kind"
      :data-active="row.active ? 'true' : 'false'"
      :title="row.title"
      :class="row.active ? '' : 'opacity-60'"
    >
      <div class="flex items-center gap-1">
        <span data-test="throttle-status" :class="['shrink-0 rounded px-1 font-semibold', KIND_BADGE[row.kind]]">
          {{ row.code }}
        </span>
        <span class="min-w-0 truncate font-medium text-gray-700 dark:text-gray-200">{{ row.model }}</span>
        <span
          data-test="throttle-state"
          :class="[
            'ml-auto shrink-0 tabular-nums',
            row.active ? 'font-medium text-amber-700 dark:text-amber-300' : 'text-gray-400 dark:text-gray-500'
          ]"
        >
          {{ row.state }}
        </span>
      </div>
      <div data-test="throttle-detail" class="truncate text-gray-500 dark:text-gray-400">{{ row.detail }}</div>
    </div>

    <div v-if="hiddenRows.length > 0" data-test="throttle-more" class="text-gray-400 dark:text-gray-500" :title="hiddenTitle">
      {{ t('admin.accounts.modelCooldown.notice.more', { n: hiddenRows.length }) }}
    </div>
  </div>
</template>

<script setup lang="ts">
/* ==========================================================================
 * 账号列表「用量窗口」下方的限流提示块
 * --------------------------------------------------------------------------
 * 数据源：utils/modelCooldown#listThrottleEvents —— 每个模型最近一次 429 / 502，
 *        冷却过期后仍保留（近 24h），新旧后端数据统一成同一形状。
 * 每行：状态码徽标（429 琥珀 / 5xx 过载 玫红）· 模型 · 剩余或「已恢复」
 *      次行：多久前 · 上游建议 vs 实际冷却（utils/cooldownText）
 * 最新在前，最多 VISIBLE_LIMIT 行，其余收成「+N」。
 * 时间流逝靠共享心跳 useNowTick 驱动，到期自动转为「已恢复」。
 * ========================================================================== */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useNowTick } from '@/composables/useNowTick'
import type { Account } from '@/types'
import { formatRemaining } from '@/utils/cooldownTime'
import { cooldownSummary, cooldownWaitLabel } from '@/utils/cooldownText'
import { cooldownStatusCode, listThrottleEvents, throttleKind, type ThrottleKind } from '@/utils/modelCooldown'

const VISIBLE_LIMIT = 3

const KIND_BADGE: Record<ThrottleKind, string> = {
  rate_limit: 'bg-amber-200/80 text-amber-900 dark:bg-amber-800/50 dark:text-amber-200',
  overload: 'bg-rose-200/80 text-rose-900 dark:bg-rose-800/50 dark:text-rose-200',
  other: 'bg-gray-200 text-gray-700 dark:bg-dark-600 dark:text-gray-300'
}

const props = defineProps<{ account: Account }>()

const { t } = useI18n()
const { now } = useNowTick()

const events = computed(() => listThrottleEvents(props.account, now.value))
const anyActive = computed(() => events.value.some((e) => e.active))

const rows = computed(() =>
  events.value.map((e) => {
    const code = cooldownStatusCode(e.record)
    const ago = Number.isFinite(e.atMs)
      ? t('admin.accounts.modelCooldown.text.ago', { time: formatRemaining(now.value - e.atMs) })
      : ''
    return {
      model: e.model,
      kind: throttleKind(e.record),
      active: e.active,
      code: code !== null ? String(code) : e.record.reason || '—',
      state: e.active
        ? t('admin.accounts.modelCooldown.notice.remaining', { time: formatRemaining(e.untilMs - now.value) })
        : t('admin.accounts.modelCooldown.notice.recovered'),
      detail: [ago, cooldownWaitLabel(t, e.record)].filter(Boolean).join(' · '),
      title: [`${e.model} · ${cooldownSummary(t, e.record)}`, e.record.retry_after_source, e.record.message]
        .filter(Boolean)
        .join('\n')
    }
  })
)

const visibleRows = computed(() => rows.value.slice(0, VISIBLE_LIMIT))
const hiddenRows = computed(() => rows.value.slice(VISIBLE_LIMIT))
const hiddenTitle = computed(() => hiddenRows.value.map((r) => `${r.code} ${r.model} · ${r.state}`).join('\n'))
</script>
