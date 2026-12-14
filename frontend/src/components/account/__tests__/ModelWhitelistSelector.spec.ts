import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const copyToClipboard = vi.fn().mockResolvedValue(true)
const { syncUpstreamModels } = vi.hoisted(() => ({ syncUpstreamModels: vi.fn() }))
vi.mock('@/api/admin/accounts', () => ({
  accountsAPI: { syncUpstreamModels, syncUpstreamModelsPreview: vi.fn() }
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => (key === 'common.copy' ? '复制' : key)
    })
  }
})

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showInfo: vi.fn()
  })
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copyToClipboard
  })
}))

import ModelWhitelistSelector from '../ModelWhitelistSelector.vue'

function mountSelector() {
  return mount(ModelWhitelistSelector, {
    props: {
      modelValue: [],
      platform: 'openai'
    },
    global: {
      stubs: {
        ModelIcon: true
      }
    }
  })
}

function findModelRow(wrapper: ReturnType<typeof mountSelector>, modelId: string) {
  const row = wrapper
    .findAll('[data-testid="model-option"]')
    .find(candidate => candidate.text().includes(modelId))

  if (!row) {
    throw new Error(`Model row not found: ${modelId}`)
  }

  return row
}

describe('ModelWhitelistSelector', () => {
  beforeEach(() => {
    copyToClipboard.mockClear()
  })

  it('copies a model ID without selecting the model', async () => {
    const wrapper = mountSelector()
    await wrapper.get('div.cursor-pointer').trigger('click')

    const row = findModelRow(wrapper, 'gpt-5.6-sol')

    const copyButton = row.get('[data-testid="copy-model-id"]')
    expect(copyButton.attributes('aria-label')).toBe('复制 gpt-5.6-sol')

    await copyButton.trigger('click')
    await flushPromises()

    expect(copyToClipboard).toHaveBeenCalledWith('gpt-5.6-sol')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('keeps the existing model selection behavior', async () => {
    const wrapper = mountSelector()
    await wrapper.get('div.cursor-pointer').trigger('click')

    const row = findModelRow(wrapper, 'gpt-5.6-sol')
    await row.get('[data-testid="select-model"]').trigger('click')

    expect(wrapper.emitted('update:modelValue')).toEqual([[['gpt-5.6-sol']]])
    expect(copyToClipboard).not.toHaveBeenCalled()
  })

  it('treats upstream sync as candidates without auto-enabling models', async () => {
    syncUpstreamModels.mockResolvedValue({ models: ['upstream-special-model', 'gpt-5.6-sol'] })
    const wrapper = mount(ModelWhitelistSelector, {
      props: { modelValue: ['gpt-5.6-sol'], platform: 'openai', accountId: 23 },
      global: { stubs: { ModelIcon: true } }
    })
    const syncButton = wrapper.findAll('button').find(button => button.text().includes('admin.accounts.syncUpstreamModels'))
    expect(syncButton).toBeDefined()
    await syncButton!.trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="upstream-model-candidates"]').text()).toContain('2')
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
    expect(findModelRow(wrapper, 'upstream-special-model').exists()).toBe(true)
  })

  it.each([
    { name: 'backend says unsupported', supportsUpstreamSync: false, expected: false },
    { name: 'backend says supported', supportsUpstreamSync: true, expected: true },
    { name: 'field absent falls back to platform', supportsUpstreamSync: undefined, expected: true }
  ])('gates the sync button by supports_upstream_model_sync: $name', ({ supportsUpstreamSync, expected }) => {
    const wrapper = mount(ModelWhitelistSelector, {
      props: { modelValue: [], platform: 'gemini', accountId: 41, supportsUpstreamSync },
      global: { stubs: { ModelIcon: true } }
    })
    const syncButton = wrapper.findAll('button').find(button => button.text().includes('admin.accounts.syncUpstreamModels'))
    expect(Boolean(syncButton)).toBe(expected)
  })

  it('falls back to platform rules when the prop is omitted', () => {
    const wrapper = mount(ModelWhitelistSelector, {
      props: { modelValue: [], platform: 'gemini', accountId: 42 },
      global: { stubs: { ModelIcon: true } }
    })
    const syncButton = wrapper.findAll('button').find(button => button.text().includes('admin.accounts.syncUpstreamModels'))
    expect(syncButton).toBeDefined()
  })
})
