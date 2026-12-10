<template>
  <div
    v-if="visible"
    data-test="cooldown-notice"
    :data-state="recovered ? 'recovered' : 'active'"
    :title="event?.message || undefined"
    :class="[
      'mt-1.5 min-h-[2.5rem] max-w-[240px] space-y-0.5 rounded-md border px-1.5 py-1 text-[10px] leading-4',
      recovered
        ? 'border-gray-200 bg-gray-50 text-gray-400 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-500'
        : 'border-amber-200 bg-amber-50 text-amber-800 dark:border-amber-800/50 dark:bg-amber-900/20 dark:text-amber-300'
    ]"
  >
    <!-- 第一行：最近一次 429 / 502 —— 状态码 · 模型 · 上游等待 -->
    <div v-if="event" class="flex flex-wrap items-center gap-x-1">
      <span
        data-test="cooldown-status"
        :class="[
          'rounded px-1 font-semibold',
          recovered ? 'bg-gray-200 dark:bg-dark-600' : 'bg-amber-200/70 dark:bg-amber-800/40'
        ]"
      >
        {{ statusLabel }}
      </span>
      <span v-if="event.model" class="max-w-[110px] truncate font-medium" :title="event.model">{{ event.model }}</span>
      <span data-test="cooldown-wait">{{ waitText }}</span>
      <span v-if="recovered" data-test="cooldown-recovered" class="ml-auto font-medium">
        {{ t('admin.accounts.modelCooldown.notice.recovered') }}
      </span>
    </div>

    <!-- 第二行：冷却截止 + 倒计时（仅事件仍在冷却时） -->
    <div v-if="eventActive" data-test="cooldown-until">
      {{ t('admin.accounts.modelCooldown.notice.until', { time: formatTime(event?.rate_limit_reset_at) }) }}
      · {{ t('admin.accounts.modelCooldown.notice.remaining', { time: formatRemaining(eventUntilMs - now) }) }}
    </div>

    <!-- 第三行：当前不可调度的模型（全部活跃 model_rate_limits） -->
    <div v-if="active.length > 0" data-test="cooldown-models" class="flex flex-wrap items-center gap-0.5">
      <span class="font-medium">{{ t('admin.accounts.modelCooldown.notice.blockedModels') }}:</span>
      <span
        v-for="item in active"
        :key="item.model"
        data-test="cooldown-model"
        class="inline-flex max-w-full items-center gap-0.5 rounded bg-white/70 px-1 ring-1 ring-amber-200 dark:bg-dark-800/60 dark:ring-amber-800/50"
        :title="item.record.message || item.model"
      >
        <span class="truncate">{{ item.model }}</span>
        <span class="opacity-70">{{ formatRemaining(item.untilMs - now) }}</span>
      </span>
    </div>
  </div>
</template>

<script setup lang="ts">
/* ==========================================================================
 * 账号列表「用量窗口」下方的限流提示块
 * --------------------------------------------------------------------------
 * 数据源：extra.last_cooldown_event（最近一次冷却，过期保留）
 *        extra.model_rate_limits     （当前冷却中的模型）
 * 三态：
 *   冷却中  —— 琥珀色：状态码 / 等待 / 冷却至 + 倒计时 / 不可调度模型
 *   已恢复  —— 灰色：只剩已过期的最近事件，标「已恢复」
 *   无记录  —— 不渲染
 * 时间流逝靠共享心跳 useNowTick 驱动，到期自动转为「已恢复」。
 * ========================================================================== */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useNowTick } from '@/composables/useNowTick'
import type { Account } from '@/types'
import { formatTime } from '@/utils/format'
import { formatRemaining, parseMs } from '@/utils/cooldownTime'
import { cooldownStatusCode, cooldownWait, listActiveCooldowns, readLastCooldownEvent } from '@/utils/modelCooldown'

const props = defineProps<{ account: Account }>()

const { t } = useI18n()
const { now } = useNowTick()

const event = computed(() => readLastCooldownEvent(props.account))
const active = computed(() => listActiveCooldowns(props.account, now.value))
const eventUntilMs = computed(() => parseMs(event.value?.rate_limit_reset_at))
const eventActive = computed(() => eventUntilMs.value > now.value)

const visible = computed(() => event.value !== null || active.value.length > 0)
const recovered = computed(() => !eventActive.value && active.value.length === 0)

const statusLabel = computed(() => {
  const code = cooldownStatusCode(event.value)
  return code !== null ? String(code) : event.value?.reason || '—'
})

const waitText = computed(() => {
  const wait = cooldownWait(event.value)
  // 默认冷却时长可在设置里改：展示实际时长（reset − limited），算不出就只说「默认冷却」
  if (wait.isDefault) {
    return wait.seconds === null
      ? t('admin.accounts.modelCooldown.notice.waitDefaultUnknown')
      : t('admin.accounts.modelCooldown.notice.waitDefault', { seconds: wait.seconds })
  }
  if (wait.seconds === null) return t('admin.accounts.modelCooldown.notice.waitUnknown')
  const text = t('admin.accounts.modelCooldown.notice.wait', { seconds: wait.seconds })
  return wait.source ? `${text} · ${wait.source}` : text
})
</script>
