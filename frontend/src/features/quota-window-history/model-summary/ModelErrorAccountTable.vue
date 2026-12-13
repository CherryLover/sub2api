<template>
  <p v-if="accounts.length === 0" data-test="account-empty" class="px-2 py-2 text-xs text-gray-500 dark:text-gray-400">
    {{ t(`${NS}.noAccountOnly`) }}
  </p>
  <div v-else class="overflow-x-auto">
    <table data-test="account-table" class="w-full min-w-[860px] text-left text-xs">
      <thead class="text-[11px] text-gray-500 dark:text-gray-400">
        <tr>
          <th v-for="column in COLUMNS" :key="column" scope="col" class="whitespace-nowrap px-2 py-1.5 font-medium">
            {{ t(`${NS}.accounts.${column}`) }}
          </th>
        </tr>
      </thead>
      <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
        <tr
          v-for="row in rows"
          :key="row.id"
          data-test="account-row"
          :data-cooling="row.cooling ? 'true' : 'false'"
          :class="row.cooling ? 'bg-amber-50/70 dark:bg-amber-900/10' : ''"
        >
          <td class="max-w-[220px] px-2 py-1.5">
            <RouterLink
              data-test="account-link"
              :to="row.to"
              :title="t(`${NS}.accounts.viewAccount`)"
              class="block truncate font-medium text-primary-600 hover:underline dark:text-primary-400"
            >
              {{ row.name }}
            </RouterLink>
          </td>
          <td data-test="account-platform" class="whitespace-nowrap px-2 py-1.5 text-gray-600 dark:text-gray-300">
            {{ row.platform }}
          </td>
          <td class="px-2 py-1.5">
            <div class="flex flex-wrap gap-1">
              <span
                v-for="badge in row.badges"
                :key="badge.code"
                data-test="status-badge"
                :data-tone="badge.tone"
                :class="['whitespace-nowrap rounded px-1.5 py-0.5 font-mono tabular-nums', TONE_CLASS[badge.tone]]"
              >
                {{ badge.code }} × {{ badge.count }}
              </span>
            </div>
          </td>
          <td data-test="account-last-at" class="whitespace-nowrap px-2 py-1.5 tabular-nums text-gray-600 dark:text-gray-300">
            {{ row.lastAt }}
          </td>
          <td data-test="account-last-error" class="max-w-[320px] px-2 py-1.5 text-gray-500 dark:text-gray-400" :title="row.message">
            <span class="line-clamp-2 break-all">{{ row.message || EMPTY }}</span>
          </td>
          <td
            data-test="account-cooldown"
            :class="[
              'whitespace-nowrap px-2 py-1.5 font-medium',
              row.cooling ? 'text-amber-700 dark:text-amber-300' : 'text-gray-400 dark:text-gray-500'
            ]"
          >
            {{ row.cooldown }}
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<script setup lang="ts">
/* ==========================================================================
 * 「按模型汇总」展开后的账号子表
 * --------------------------------------------------------------------------
 *   账号（跳该账号的「按账号」视图）· 平台 · 状态码徽标 · 最近时间 · 最近错误 · 冷却
 * 冷却剩余随共享心跳（useNowTick）刷新，到期自动转为「未冷却」，无需重新拉接口。
 * ========================================================================== */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import { useNowTick } from '@/composables/useNowTick'
import { formatRemaining } from '@/utils/cooldownTime'
import { formatDateTime } from '@/utils/format'
import { quotaWindowRoute } from '../entry'
import { cooldownRemainingMs, statusBadges, type ModelErrorAccount, type StatusTone } from './modelErrorSummary'

const NS = 'admin.accounts.quotaWindowHistory.modelSummary'
const EMPTY = '—'
const COLUMNS = ['account', 'platform', 'statusCodes', 'lastAt', 'lastError', 'cooldown'] as const

const TONE_CLASS: Record<StatusTone, string> = {
  rate_limit: 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-200',
  server: 'bg-rose-100 text-rose-800 dark:bg-rose-900/40 dark:text-rose-200',
  other: 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
}

const TIME_FORMAT: Intl.DateTimeFormatOptions = {
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false
}

const props = defineProps<{ accounts: ModelErrorAccount[] }>()

const { t } = useI18n()
const { now } = useNowTick()

function cooldownLabel(remaining: number): string {
  return remaining > 0 ? t(`${NS}.accounts.cooling`, { time: formatRemaining(remaining) }) : t(`${NS}.accounts.notCooling`)
}

function toRow(account: ModelErrorAccount) {
  const remaining = cooldownRemainingMs(account, now.value)
  return {
    id: account.account_id,
    name: account.account_name || t(`${NS}.accounts.deleted`, { id: account.account_id }),
    to: quotaWindowRoute(account.account_id),
    platform: account.platform || EMPTY,
    badges: statusBadges(account.status_counts),
    lastAt: formatDateTime(account.last_at, TIME_FORMAT) || EMPTY,
    message: account.last_message,
    cooling: remaining > 0,
    cooldown: cooldownLabel(remaining)
  }
}

const rows = computed(() => props.accounts.map(toRow))
</script>
