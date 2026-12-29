// ============================================================================
// Composite 路由表单的模型候选
// ----------------------------------------------------------------------------
// 公开模型：本组已暴露模型（自定义 /v1/models + 已有精确路由）+ 本组账号模型
//           → 后端 composite 默认模型 → 前端全量预设模型
// 上游模型：本组目标平台账号的 model_mapping 模型
//           → 后端该平台默认模型 → 前端该平台预设模型
// 账号模型 = models-list-candidates(groupId, p) − models-list-candidates(0, p)，
// 后端已按账号平台过滤并剔除下线的 OAuth 模型，因此无需新增接口。
// ============================================================================

import { computed, ref, watch, type Ref } from 'vue'
import { adminAPI } from '@/api/admin'
import { allModels, getModelsByPlatform } from '@/composables/useModelWhitelist'
import type { AdminGroup, CompositeModelRoute, GroupPlatform } from '@/types'

// type 而非 interface：需可赋值给 Select 的 Record<string, unknown> 选项。
export type ModelChoice = {
  value: string
  label: string
  fromGroup: boolean
}

interface PlatformCandidates {
  groupModels: string[]
  defaultModels: string[]
}

const ALL_PRESET_MODELS = allModels.map((option) => option.value)

/** 去重合并：本组模型在前并打标，预设模型在后。 */
export function mergeModelChoices(
  groupModels: readonly string[],
  presetModels: readonly string[]
): ModelChoice[] {
  const seen = new Set<string>()
  const choices: ModelChoice[] = []
  const push = (raw: string, fromGroup: boolean) => {
    const value = raw.trim()
    if (!value || seen.has(value)) return
    seen.add(value)
    choices.push({ value, label: value, fromGroup })
  }
  groupModels.forEach((model) => push(model, true))
  presetModels.forEach((model) => push(model, false))
  return choices
}

/** 从分组候选中拆出账号贡献的模型（不在平台默认列表里的部分）。 */
export function splitCandidates(groupList: string[], defaultList: string[]): PlatformCandidates {
  const defaults = new Set(defaultList)
  return {
    groupModels: groupList.filter((model) => !defaults.has(model)),
    defaultModels: groupList.filter((model) => defaults.has(model))
  }
}

/** 本组对外暴露的模型：启用的自定义模型列表 + 精确匹配路由的公开模型。 */
export function exposedGroupModels(
  group: AdminGroup | null,
  routes: readonly CompositeModelRoute[]
): string[] {
  const listed = group?.models_list_config?.enabled ? group.models_list_config.models : []
  const routed = routes.filter((route) => route.match_type === 'exact').map((route) => route.public_model)
  return [...listed, ...routed]
}

async function fetchCandidates(groupId: number, platform: GroupPlatform): Promise<PlatformCandidates> {
  const [groupList, defaultList] = await Promise.all([
    adminAPI.groups.getModelsListCandidates(groupId, platform),
    adminAPI.groups.getModelsListCandidates(0, platform)
  ])
  return splitCandidates(groupList, defaultList)
}

export function useCompositeRouteModelOptions(
  group: Ref<AdminGroup | null>,
  routes: Ref<CompositeModelRoute[]>,
  targetPlatform: Ref<GroupPlatform>
) {
  // 缓存键含分组 id：迟到的旧分组响应只会落到自己的键下，不会污染当前分组。
  const cache = ref<Record<string, PlatformCandidates>>({})
  const pending = new Set<string>()
  const keyOf = (platform: GroupPlatform) => `${group.value?.id ?? 0}:${platform}`

  const load = async (platform: GroupPlatform) => {
    const groupId = group.value?.id
    const key = keyOf(platform)
    if (!groupId || cache.value[key] || pending.has(key)) return
    pending.add(key)
    try {
      // 先 await 再展开：展开发生在 await 之前会用旧快照覆盖并发写入的其他平台。
      const candidates = await fetchCandidates(groupId, platform)
      cache.value = { ...cache.value, [key]: candidates }
    } catch {
      // 拉取失败时退回前端预设列表，表单仍可手动输入。
    } finally {
      pending.delete(key)
    }
  }

  watch(
    [() => group.value?.id, targetPlatform],
    ([groupId], previous) => {
      // 每次打开/切换分组都重新拉取，账号映射的改动能及时反映。
      if (groupId !== previous?.[0]) cache.value = {}
      void load('composite')
      void load(targetPlatform.value)
    },
    { immediate: true }
  )

  const publicModelOptions = computed(() => {
    const candidates = cache.value[keyOf('composite')]
    return mergeModelChoices(
      [...exposedGroupModels(group.value, routes.value), ...(candidates?.groupModels ?? [])],
      [...(candidates?.defaultModels ?? []), ...ALL_PRESET_MODELS]
    )
  })

  const upstreamModelOptions = computed(() => {
    const candidates = cache.value[keyOf(targetPlatform.value)]
    return mergeModelChoices(candidates?.groupModels ?? [], [
      ...(candidates?.defaultModels ?? []),
      ...getModelsByPlatform(targetPlatform.value)
    ])
  })

  return { publicModelOptions, upstreamModelOptions }
}
