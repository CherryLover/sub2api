<template>
  <Select
    :model-value="modelValue"
    :options="options"
    :placeholder="placeholder"
    :search-placeholder="t('admin.groups.compositeRoutes.modelSearchPlaceholder')"
    :creatable-prefix="t('admin.groups.compositeRoutes.useCustomModel')"
    :aria-label="ariaLabel"
    searchable
    creatable
    clearable
    @update:model-value="onUpdate"
  >
    <template #option="{ option, selected }">
      <span class="select-option-label" :class="option._creatable && 'italic text-gray-500 dark:text-dark-300'">
        {{ option.label }}
      </span>
      <span
        v-if="option.fromGroup"
        class="shrink-0 rounded bg-primary-50 px-1.5 py-0.5 text-[10px] font-medium text-primary-600 dark:bg-primary-900/30 dark:text-primary-300"
      >
        {{ t('admin.groups.compositeRoutes.groupModelTag') }}
      </span>
      <Icon v-if="selected" name="check" size="sm" class="text-primary-500" :stroke-width="2" />
    </template>
  </Select>
</template>

<script setup lang="ts">
// 可搜索的模型下拉：基于通用 Select 的 searchable + creatable，
// 列表外的模型名（前缀路由、新模型）仍可通过“使用 "xxx"”直接录入。
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import Icon from '@/components/icons/Icon.vue'
import type { ModelChoice } from './useCompositeRouteModelOptions'

defineProps<{
  modelValue: string
  options: ModelChoice[]
  placeholder?: string
  ariaLabel?: string
}>()

const emit = defineEmits<{ (e: 'update:modelValue', value: string): void }>()
const { t } = useI18n()

// Select 清空时给出 null，表单字段统一保持字符串。
const onUpdate = (value: string | number | boolean | null) => {
  emit('update:modelValue', value == null ? '' : String(value).trim())
}
</script>
