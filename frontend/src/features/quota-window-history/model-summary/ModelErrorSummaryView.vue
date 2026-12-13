<template>
  <AppLayout>
    <div class="w-full min-w-0 space-y-5 pb-8">
      <QuotaWindowViewSwitch current="models" />

      <header
        class="page-header mb-0 rounded-3xl bg-white p-5 shadow-sm ring-1 ring-gray-900/5 dark:bg-dark-800 dark:ring-dark-700 sm:p-6"
      >
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div class="min-w-0">
            <h1 class="page-title flex items-center gap-2 text-xl font-black text-gray-900 dark:text-white">
              <span
                class="inline-flex h-8 w-8 items-center justify-center rounded-xl bg-primary-50 text-primary-600 dark:bg-primary-900/30 dark:text-primary-400"
              >
                <Icon name="chartBar" size="sm" />
              </span>
              {{ t(`${NS}.title`) }}
            </h1>
            <p class="page-description mt-1.5 max-w-3xl text-xs leading-5 text-gray-500 dark:text-gray-400">
              {{ t(`${NS}.description`) }}
            </p>
          </div>
          <button
            type="button"
            data-test="refresh-button"
            class="btn btn-secondary btn-sm shrink-0 whitespace-nowrap"
            :disabled="loading"
            @click="load"
          >
            <Icon name="refresh" size="xs" class="mr-1" :class="{ 'animate-spin': loading }" />
            {{ loading ? t('admin.accounts.quotaWindowHistory.refreshing') : t('admin.accounts.quotaWindowHistory.refresh') }}
          </button>
        </div>

        <div class="mt-4 flex flex-col gap-3 sm:flex-row sm:items-end">
          <div class="flex flex-col gap-1">
            <span class="text-[11px] font-medium text-gray-500 dark:text-gray-400">{{ t(`${NS}.range`) }}</span>
            <div role="radiogroup" :aria-label="t(`${NS}.range`)" class="inline-flex h-9 rounded-xl bg-gray-100 p-1 dark:bg-dark-700">
              <button
                v-for="option in MODEL_ERROR_RANGES"
                :key="option"
                type="button"
                role="radio"
                :aria-checked="option === range"
                :data-test="`range-${option}`"
                :class="[
                  'min-w-[64px] rounded-lg px-3 text-sm font-medium transition-all duration-150 active:scale-95',
                  option === range
                    ? 'bg-white text-primary-700 shadow-sm dark:bg-dark-800 dark:text-primary-300'
                    : 'text-gray-500 hover:text-gray-800 dark:text-gray-400 dark:hover:text-gray-200'
                ]"
                @click="updateQuery(option, platform)"
              >
                {{ t(`${NS}.range${option}`) }}
              </button>
            </div>
          </div>
          <div class="flex min-w-0 flex-col gap-1 sm:w-56">
            <span class="text-[11px] font-medium text-gray-500 dark:text-gray-400">{{ t(`${NS}.platform`) }}</span>
            <Select
              data-test="platform-select"
              :model-value="platform"
              :options="platformOptions"
              :aria-label="t(`${NS}.platform`)"
              @update:model-value="(value) => updateQuery(range, String(value ?? ''))"
            />
          </div>
        </div>
      </header>

      <section v-if="loadError" data-test="error-state" :class="STATE_CARD">
        <p class="text-sm font-medium text-red-600 dark:text-red-400">{{ t(`${NS}.loadError`) }}</p>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ loadError }}</p>
        <button type="button" data-test="retry-button" class="btn btn-secondary btn-sm mt-4" @click="load">
          {{ t('admin.accounts.quotaWindowHistory.retry') }}
        </button>
      </section>
      <section v-else-if="!summary" data-test="loading-state" :class="STATE_CARD">
        <p class="text-sm text-gray-500 dark:text-gray-400">{{ t(`${NS}.loading`) }}</p>
      </section>
      <section v-else-if="summary.models.length === 0" data-test="empty-state" :class="STATE_CARD">
        <p class="text-sm font-medium text-gray-700 dark:text-gray-200">{{ t(`${NS}.empty.title`) }}</p>
        <p class="mx-auto mt-1 max-w-md text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t(`${NS}.empty.description`) }}</p>
      </section>
      <template v-else>
        <p
          v-if="summary.truncated"
          data-test="truncated-notice"
          class="rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:bg-amber-500/10 dark:text-amber-300"
        >
          {{ t(`${NS}.truncated`) }}
        </p>
        <ModelErrorTable :items="summary.models" />
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
/* ==========================================================================
 * 周期明细 ·「按模型汇总」视图：/admin/quota-windows?view=models&range=&platform=
 * --------------------------------------------------------------------------
 * 路由即状态：时间范围 / 平台只改 URL（replace），加载统一由 watch 驱动。
 * 请求序号防乱序：快速切换筛选时只认最后一次请求的结果。
 * ========================================================================== */
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'

import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import { CONCRETE_PLATFORM_OPTIONS } from '@/constants/platforms'
import QuotaWindowViewSwitch from '../components/QuotaWindowViewSwitch.vue'
import { quotaWindowViewRoute } from '../entry'
import ModelErrorTable from './ModelErrorTable.vue'
import {
  MODEL_ERROR_RANGES,
  buildModelErrorParams,
  fetchModelErrorSummary,
  modelErrorQuery,
  parseModelErrorPlatform,
  parseModelErrorRange,
  type ModelErrorRange,
  type ModelErrorSummary
} from './modelErrorSummary'

const NS = 'admin.accounts.quotaWindowHistory.modelSummary'
const STATE_CARD = 'rounded-2xl bg-white p-10 text-center shadow-sm ring-1 ring-gray-900/5 dark:bg-dark-800 dark:ring-dark-700'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const range = computed(() => parseModelErrorRange(route.query.range))
const platform = computed(() => parseModelErrorPlatform(route.query.platform))
const platformOptions = computed(() => [
  { value: '', label: t(`${NS}.allPlatforms`) },
  ...CONCRETE_PLATFORM_OPTIONS.map((option) => ({ value: option.value, label: option.label }))
])

const summary = ref<ModelErrorSummary | null>(null)
const loading = ref(false)
const loadError = ref<string | null>(null)
let requestSeq = 0

function updateQuery(nextRange: ModelErrorRange, nextPlatform: string): void {
  if (nextRange === range.value && nextPlatform === platform.value) return
  void router.replace(quotaWindowViewRoute('models', modelErrorQuery(nextRange, nextPlatform)))
}

async function load(): Promise<void> {
  const seq = ++requestSeq
  loading.value = true
  loadError.value = null
  try {
    const result = await fetchModelErrorSummary(buildModelErrorParams(range.value, platform.value, Date.now()))
    if (seq === requestSeq) summary.value = result
  } catch (error) {
    if (seq === requestSeq) loadError.value = error instanceof Error ? error.message : String(error)
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

watch([range, platform], () => {
  summary.value = null
  void load()
})
onMounted(load)
</script>
