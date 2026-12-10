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
      <div v-if="entries.length > 0" class="flex items-center gap-2">
        <span data-test="cooldown-count" class="badge badge-warning">
          {{ t('admin.accounts.modelCooldown.panel.count', { count: entries.length }) }}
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
              : t('admin.accounts.modelCooldown.panel.expand', { count: entries.length })
          }}
        </button>
      </div>
    </header>

    <p v-if="loadFailed" data-test="cooldown-load-failed" class="mt-3 text-xs text-red-500 dark:text-red-400">
      {{ t('admin.accounts.modelCooldown.panel.loadFailed') }}
    </p>
    <p v-else-if="entries.length === 0" data-test="cooldown-empty" class="mt-3 text-xs text-gray-500 dark:text-gray-400">
      {{ t('admin.accounts.modelCooldown.panel.empty') }}
    </p>

    <!-- 冷却条目：≤3 条直接展开；>3 条默认折叠，点击展开 -->
    <ul v-else-if="!collapsible || expanded" data-test="cooldown-list" class="mt-3 divide-y divide-gray-100 dark:divide-dark-700">
      <li
        v-for="row in rows"
        :key="row.model"
        data-test="cooldown-row"
        class="grid grid-cols-2 gap-x-4 gap-y-1 py-2 text-xs sm:grid-cols-[minmax(0,2fr)_minmax(0,1.4fr)_minmax(0,1.6fr)_minmax(0,1fr)]"
        :title="row.message || undefined"
      >
        <span class="col-span-2 truncate font-medium text-gray-900 dark:text-white sm:col-span-1">{{ row.model }}</span>
        <span class="text-gray-600 dark:text-gray-300">
          <span class="text-gray-400 sm:hidden">{{ t('admin.accounts.modelCooldown.panel.reason') }} </span>{{ row.reason }}
        </span>
        <span class="truncate text-gray-600 dark:text-gray-300">
          <span class="text-gray-400 sm:hidden">{{ t('admin.accounts.modelCooldown.panel.waitSource') }} </span>{{ row.wait }}
        </span>
        <span data-test="cooldown-remaining" class="font-mono text-amber-600 dark:text-amber-400 sm:text-right">
          {{ row.remaining }}
        </span>
      </li>
    </ul>
  </section>
</template>

<script setup lang="ts">
/* ==========================================================================
 * 周期明细页「限流情况」：列出该账号当前冷却中的模型
 * --------------------------------------------------------------------------
 * 每行：模型 · 原因 / 状态码 · 等待来源 · 剩余时间
 * 到期条目随共享心跳自动剔除；条目数跨过阈值时折叠态由 collapsible 决定。
 * ========================================================================== */
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useNowTick } from '@/composables/useNowTick'
import type { Account } from '@/types'
import { formatRemaining } from '@/utils/cooldownTime'
import { cooldownStatusCode, cooldownWait, listActiveCooldowns } from '@/utils/modelCooldown'

const INLINE_LIMIT = 3

const props = withDefaults(defineProps<{ account: Account | null; loadFailed?: boolean }>(), { loadFailed: false })

const { t } = useI18n()
const { now } = useNowTick()
const expanded = ref(false)

const entries = computed(() => listActiveCooldowns(props.account, now.value))
const collapsible = computed(() => entries.value.length > INLINE_LIMIT)

const rows = computed(() =>
  entries.value.map(({ model, untilMs, record }) => {
    const code = cooldownStatusCode(record)
    const reason = [record.reason, code !== null && !record.reason?.includes(String(code)) ? String(code) : '']
      .filter(Boolean)
      .join(' · ')
    const wait = cooldownWait(record)
    const source = wait.isDefault
      ? t('admin.accounts.modelCooldown.source.default')
      : wait.source || t('admin.accounts.modelCooldown.source.unknown')
    return {
      model,
      reason: reason || '—',
      wait: wait.seconds !== null ? `${wait.seconds}s · ${source}` : source,
      remaining: formatRemaining(untilMs - now.value),
      message: record.message ?? ''
    }
  })
)
</script>
