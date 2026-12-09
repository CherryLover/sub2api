<template>
  <header
    class="page-header mb-0 rounded-3xl bg-white p-5 shadow-sm ring-1 ring-gray-900/5 dark:bg-dark-800 dark:ring-dark-700 sm:p-6"
  >
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0">
        <button
          type="button"
          data-test="back-to-accounts"
          class="mb-2 inline-flex items-center gap-1 text-xs text-gray-500 transition-colors hover:text-primary-600 dark:text-gray-400 dark:hover:text-primary-400"
          @click="emit('back')"
        >
          <Icon name="arrowLeft" size="xs" />
          {{ t('admin.accounts.quotaWindowHistory.back') }}
        </button>
        <h1 class="page-title flex items-center gap-2 text-xl font-black text-gray-900 dark:text-white">
          <span
            class="inline-flex h-8 w-8 items-center justify-center rounded-xl bg-primary-50 text-primary-600 dark:bg-primary-900/30 dark:text-primary-400"
          >
            <Icon name="chartBar" size="sm" />
          </span>
          {{ t('admin.accounts.quotaWindowHistory.title') }}
        </h1>
        <p class="page-description mt-1.5 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.quotaWindowHistory.description') }}
        </p>
      </div>
      <button
        type="button"
        data-test="refresh-button"
        class="btn btn-secondary btn-sm shrink-0 whitespace-nowrap"
        :disabled="loading"
        @click="emit('refresh')"
      >
        <Icon name="refresh" size="xs" class="mr-1" :class="{ 'animate-spin': loading }" />
        {{ loading ? t('admin.accounts.quotaWindowHistory.refreshing') : t('admin.accounts.quotaWindowHistory.refresh') }}
      </button>
    </div>

    <div class="mt-4 flex flex-col gap-3 sm:flex-row sm:items-end">
      <label class="flex min-w-0 flex-1 flex-col gap-1 sm:max-w-sm">
        <span class="text-[11px] font-medium text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.quotaWindowHistory.toolbar.account') }}
        </span>
        <select
          data-test="account-select"
          class="input h-9 py-1 text-sm"
          :value="accountId"
          @change="onAccountChange"
        >
          <option v-for="option in accounts" :key="option.id" :value="option.id">
            {{ option.name }} · {{ option.platform }}/{{ option.type }}
          </option>
        </select>
      </label>

      <div class="flex flex-col gap-1">
        <span class="text-[11px] font-medium text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.quotaWindowHistory.toolbar.window') }}
        </span>
        <div
          role="radiogroup"
          :aria-label="t('admin.accounts.quotaWindowHistory.toolbar.window')"
          class="inline-flex h-9 rounded-xl bg-gray-100 p-1 dark:bg-dark-700"
        >
          <button
            v-for="option in windowOptions"
            :key="option.value"
            type="button"
            role="radio"
            :aria-checked="option.value === windowType"
            :data-test="`window-${option.value}`"
            :class="[
              'min-w-[72px] rounded-lg px-3 text-sm font-medium transition-all duration-150 active:scale-95',
              option.value === windowType
                ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-800 dark:text-primary-300'
                : 'text-gray-500 hover:text-gray-800 dark:text-gray-400 dark:hover:text-gray-200'
            ]"
            @click="emit('update:windowType', option.value)"
          >
            {{ option.label }}
          </button>
        </div>
      </div>

      <p
        v-if="accountsLoadFailed"
        data-test="accounts-load-failed"
        class="rounded-lg bg-amber-50 px-2 py-1 text-[11px] text-amber-700 dark:bg-amber-500/10 dark:text-amber-300 sm:self-center"
      >
        {{ t('admin.accounts.quotaWindowHistory.toolbar.accountsLoadFailed') }}
      </p>
    </div>
  </header>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import Icon from '@/components/icons/Icon.vue'
import type { QuotaWindowType } from '@/types'
import type { QuotaWindowAccountOption } from '../quotaWindowHistory'

defineProps<{
  accounts: QuotaWindowAccountOption[]
  accountId: number
  windowType: QuotaWindowType
  loading: boolean
  accountsLoadFailed: boolean
}>()

const emit = defineEmits<{
  'update:accountId': [id: number]
  'update:windowType': [type: QuotaWindowType]
  refresh: []
  back: []
}>()

const { t } = useI18n()

const windowOptions = computed<Array<{ value: QuotaWindowType; label: string }>>(() => [
  { value: '5h', label: t('admin.accounts.quotaWindowHistory.toolbar.window5h') },
  { value: '7d', label: t('admin.accounts.quotaWindowHistory.toolbar.window7d') }
])

function onAccountChange(event: Event): void {
  const id = Number((event.target as HTMLSelectElement).value)
  if (Number.isFinite(id) && id > 0) emit('update:accountId', id)
}
</script>
