import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { nextTick, ref } from 'vue'
import type { AdminGroup, CompositeModelRoute, GroupPlatform } from '@/types'
import {
  exposedGroupModels,
  mergeModelChoices,
  splitCandidates,
  useCompositeRouteModelOptions
} from '../useCompositeRouteModelOptions'

const mocks = vi.hoisted(() => ({ getModelsListCandidates: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { groups: mocks } }))

// 后端候选：id=0 只返回平台默认；分组 id 返回默认 + 本组账号映射模型。
const DEFAULTS: Record<string, string[]> = {
  composite: ['claude-sonnet-4-5', 'gpt-5'],
  openai: ['gpt-5', 'gpt-5-mini'],
  deepseek: ['claude-sonnet-4-5']
}
const ACCOUNT_MODELS: Record<string, string[]> = {
  composite: ['my-openai-alias', 'deepseek-v4-pro'],
  openai: ['my-openai-alias'],
  deepseek: ['deepseek-v4-pro']
}

const route = (publicModel: string, matchType: 'exact' | 'prefix') =>
  ({ public_model: publicModel, match_type: matchType } as CompositeModelRoute)

beforeEach(() => {
  mocks.getModelsListCandidates.mockImplementation(async (id: number, platform: string) =>
    id === 0 ? DEFAULTS[platform] : [...DEFAULTS[platform], ...ACCOUNT_MODELS[platform]]
  )
})
afterEach(() => vi.resetAllMocks())

describe('composite route model option helpers', () => {
  it('merges with group models first, trimmed and deduped', () => {
    expect(mergeModelChoices([' a ', 'b'], ['b', 'c', ''])).toEqual([
      { value: 'a', label: 'a', fromGroup: true },
      { value: 'b', label: 'b', fromGroup: true },
      { value: 'c', label: 'c', fromGroup: false }
    ])
  })

  it('splits account-contributed models from platform defaults', () => {
    expect(splitCandidates(['gpt-5', 'alias'], ['gpt-5', 'retired'])).toEqual({
      groupModels: ['alias'],
      defaultModels: ['gpt-5']
    })
  })

  it('collects exposed models from enabled models list and exact routes only', () => {
    const group = { models_list_config: { enabled: true, models: ['listed'] } } as AdminGroup
    expect(exposedGroupModels(group, [route('exact-one', 'exact'), route('gpt-', 'prefix')])).toEqual([
      'listed',
      'exact-one'
    ])
    const disabled = { models_list_config: { enabled: false, models: ['listed'] } } as AdminGroup
    expect(exposedGroupModels(disabled, [])).toEqual([])
  })
})

describe('useCompositeRouteModelOptions', () => {
  const setup = (platform: GroupPlatform = 'openai') => {
    const group = ref<AdminGroup | null>({ id: 7, platform: 'composite' } as AdminGroup)
    const routes = ref<CompositeModelRoute[]>([route('public-exact', 'exact')])
    const target = ref<GroupPlatform>(platform)
    return { group, routes, target, ...useCompositeRouteModelOptions(group, routes, target) }
  }

  it('offers group models first, then backend defaults, then frontend presets', async () => {
    const { publicModelOptions, upstreamModelOptions } = setup()
    await flushPromises()

    const upstream = upstreamModelOptions.value
    expect(upstream.slice(0, 3)).toEqual([
      { value: 'my-openai-alias', label: 'my-openai-alias', fromGroup: true },
      { value: 'gpt-5', label: 'gpt-5', fromGroup: false },
      { value: 'gpt-5-mini', label: 'gpt-5-mini', fromGroup: false }
    ])
    expect(upstream.length).toBeGreaterThan(3)
    expect(upstream.some((option) => option.value.startsWith('claude-'))).toBe(false)

    const publicValues = publicModelOptions.value.map((option) => option.value)
    expect(publicValues.slice(0, 3)).toEqual(['public-exact', 'my-openai-alias', 'deepseek-v4-pro'])
    expect(publicValues).toContain('claude-sonnet-4-5')
    expect(new Set(publicValues).size).toBe(publicValues.length)
  })

  it('refreshes the upstream list when the target platform changes', async () => {
    const { target, upstreamModelOptions } = setup()
    await flushPromises()
    target.value = 'deepseek'
    await nextTick()
    await flushPromises()

    expect(upstreamModelOptions.value[0]).toEqual({ value: 'deepseek-v4-pro', label: 'deepseek-v4-pro', fromGroup: true })
    expect(mocks.getModelsListCandidates).toHaveBeenCalledWith(7, 'deepseek')
    expect(mocks.getModelsListCandidates).toHaveBeenCalledWith(0, 'deepseek')
  })

  it('falls back to frontend presets when the candidates request fails', async () => {
    mocks.getModelsListCandidates.mockRejectedValue(new Error('boom'))
    const { upstreamModelOptions } = setup()
    await flushPromises()

    expect(upstreamModelOptions.value.length).toBeGreaterThan(0)
    expect(upstreamModelOptions.value.every((option) => !option.fromGroup)).toBe(true)
  })

  it('does not fetch without a group and refetches when a group is reopened', async () => {
    const { group } = setup()
    await flushPromises()
    const callsAfterOpen = mocks.getModelsListCandidates.mock.calls.length
    group.value = null
    await nextTick()
    await flushPromises()
    expect(mocks.getModelsListCandidates.mock.calls.length).toBe(callsAfterOpen)

    group.value = { id: 7, platform: 'composite' } as AdminGroup
    await nextTick()
    await flushPromises()
    expect(mocks.getModelsListCandidates.mock.calls.length).toBe(callsAfterOpen * 2)
  })
})
