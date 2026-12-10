<template>
  <section
    data-test="cooldown-panel"
    class="rounded-2xl bg-white p-4 shadow-sm ring-1 ring-gray-900/5 dark:bg-dark-800 dark:ring-dark-700"
  >
    <header class="flex flex-wrap items-baseline justify-between gap-2">
      <div class="min-w-0">
        <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('admin.accounts.modelCooldown.panel.title') }}
        </h2>
        <p class="mt-0.5 text-[11px] text-gray-400 dark:text-gray-500">
          {{ t('admin.accounts.modelCooldown.panel.subtitle') }}
        </p>
      </div>
      <div v-if="rows.length > 0" class="flex items-center gap-2">
        <span data-test="cooldown-count" :class="['badge', activeCount > 0 ? 'badge-warning' : 'badge-gray']">
          {{ t('admin.accounts.modelCooldown.panel.count', { count: rows.length, active: activeCount }) }}
        </span>
        <button
          v-if="collapsible"
          type="button"
          data-test="cooldown-toggle"
          class="text-xs font-medium text-primary-600 hover:underline dark:text-primary-400"
          :aria-expanded="expanded"
          @click="expanded = !expanded"
        >
          {{
            expanded
              ? t('admin.accounts.modelCooldown.panel.collapse')
              : t('admin.accounts.modelCooldown.panel.expand', { count: rows.length })
          }}
        </button>
      </div>
    </header>

    <p v-if="loadFailed" data-test="cooldown-load-failed" class="mt-3 text-xs text-red-500 dark:text-red-400">
      {{ t('admin.accounts.modelCooldown.panel.loadFailed') }}
    </p>
    <p v-else-if="rows.length === 0" data-test="cooldown-empty" class="mt-3 text-xs text-gray-500 dark:text-gray-400">
      {{ t('admin.accounts.modelCooldown.panel.empty') }}
    </p>

    <!-- 限流条目：≤3 条直接展开；>3 条默认折叠，点击展开。冷却中的行高亮 -->
    <ul v-else-if="!collapsible || expanded" data-test="cooldown-list" class="mt-3 space-y-1">
      <li
        v-for="row in rows"
        :key="row.model"
        data-test="cooldown-row"
        :data-kind="row.kind"
        :data-active="row.active ? 'true' : 'false'"
        :title="row.title"
        :class="[
          'grid grid-cols-2 gap-x-4 gap-y-1 rounded-lg px-2 py-1.5 text-xs',
          'sm:grid-cols-[minmax(0,1.6fr)_minmax(0,1.2fr)_minmax(0,2.2fr)_minmax(0,0.8fr)_minmax(0,0.9fr)]',
          row.active ? 'bg-amber-50 ring-1 ring-amber-200 dark:bg-amber-900/20 dark:ring-amber-800/50' : 'text-gray-500'
        ]"
      >
        <span class="col-span-2 truncate font-medium text-gray-900 dark:text-white sm:col-span-1">{{ row.model }}</span>
        <span data-test="cooldown-reason">
          <span :class="['rounded px-1.5 py-0.5 font-medium', KIND_BADGE[row.kind]]">{{ row.reason }}</span>
        </span>
        <span data-test="cooldown-wait" class="text-gray-600 dark:text-gray-300">
          <span class="text-gray-400 sm:hidden">{{ t('admin.accounts.modelCooldown.panel.wait') }} </span>{{ row.wait }}
        </span>
        <span data-test="cooldown-ago" class="tabular-nums text-gray-400 dark:text-gray-500">{{ row.ago }}</span>
        <span
          data-test="cooldown-remaining"
          :class="[
            'font-mono sm:text-right',
            row.active ? 'text-amber-600 dark:text-amber-400' : 'text-gray-400 dark:text-gray-500'
          ]"
        >
          {{ row.state }}
        </span>
      </li>
    </ul>
  </section>
</template>

<script setup lang="ts">
/* ==========================================================================
 * 周期明细页「限流情况」：该账号近 24h 每个模型最近一次上游 429 / 502
 * --------------------------------------------------------------------------
 * 数据源：utils/modelCooldown#listThrottleEvents（model_throttle_last 为主，
 *        旧后端由当前冷却 + 最近事件拼出），最新在前。
 * 每行：模型 · 上游错误 · 上游建议 vs 实际冷却 · 多久前 · 剩余 / 已恢复
 * 冷却中的行高亮；到期随共享心跳自动转为「已恢复」，不会消失。
 * ========================================================================== */
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useNowTick } from '@/composables/useNowTick'
import type { Account } from '@/types'
import { formatRemaining } from '@/utils/cooldownTime'
import { cooldownWaitLabel, throttleReasonLabel } from '@/utils/cooldownText'
import { listThrottleEvents, throttleKind, type ThrottleKind } from '@/utils/modelCooldown'

const INLINE_LIMIT = 3

const KIND_BADGE: Record<ThrottleKind, string> = {
  rate_limit: 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-200',
  overload: 'bg-rose-100 text-rose-800 dark:bg-rose-900/40 dark:text-rose-200',
  other: 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
}

const props = withDefaults(defineProps<{ account: Account | null; loadFailed?: boolean }>(), { loadFailed: false })

const { t } = useI18n()
const { now } = useNowTick()
const expanded = ref(false)

const rows = computed(() =>
  listThrottleEvents(props.account, now.value).map(({ model, record, atMs, untilMs, active }) => ({
    model,
    active,
    kind: throttleKind(record),
    reason: throttleReasonLabel(t, record) || '—',
    wait: cooldownWaitLabel(t, record) || '—',
    ago: Number.isFinite(atMs)
      ? t('admin.accounts.modelCooldown.text.ago', { time: formatRemaining(now.value - atMs) })
      : '—',
    state: active ? formatRemaining(untilMs - now.value) : t('admin.accounts.modelCooldown.notice.recovered'),
    title: [record.retry_after_source, record.message].filter(Boolean).join('\n') || undefined
  }))
)

const activeCount = computed(() => rows.value.filter((r) => r.active).length)
const collapsible = computed(() => rows.value.length > INLINE_LIMIT)
</script>
