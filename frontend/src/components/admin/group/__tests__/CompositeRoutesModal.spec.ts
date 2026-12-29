import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import type { AdminGroup, CompositeModelRoute } from '@/types'
import { CONCRETE_PLATFORM_OPTIONS } from '@/constants/platforms'
import CompositeRoutesModal from '../CompositeRoutesModal.vue'

const mocks = vi.hoisted(() => ({
  listCompositeRoutes: vi.fn(),
  createCompositeRoute: vi.fn(),
  updateCompositeRoute: vi.fn(),
  deleteCompositeRoute: vi.fn(),
  previewCompositeRoute: vi.fn(),
  getModelsListCandidates: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn()
}))
vi.mock('@/api/admin', () => ({ adminAPI: { groups: mocks } }))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError: mocks.showError, showSuccess: mocks.showSuccess })
}))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key })
}))
enableAutoUnmount(afterEach)

const GROUP = { id: 7, name: 'Mixed', platform: 'composite' } as AdminGroup

const route = (overrides: Partial<CompositeModelRoute>): CompositeModelRoute =>
  ({
    id: 1,
    group_id: GROUP.id,
    public_model: 'gpt-5',
    match_type: 'exact',
    target_platform: 'openai',
    upstream_model: '',
    endpoint: 'any',
    priority: 100,
    enabled: true,
    notes: '',
    ...overrides
  }) as CompositeModelRoute

const stubs = {
  BaseDialog: {
    props: ['show', 'title'],
    template: '<div v-if="show"><h2>{{ title }}</h2><slot /><slot name="footer" /></div>'
  },
  Select: {
    props: ['modelValue', 'options'],
    emits: ['update:modelValue'],
    template:
      '<select :value="modelValue" @change="$emit(\'update:modelValue\', $event.target.value)">' +
      '<option v-for="o in options" :key="o.value" :value="o.value">{{ o.label }}</option></select>'
  },
  ModelCombobox: {
    props: ['modelValue', 'options'],
    emits: ['update:modelValue'],
    template: '<input class="combo" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />'
  },
  Icon: true,
  PlatformIcon: true
}

beforeEach(() => {
  vi.resetAllMocks()
  mocks.getModelsListCandidates.mockResolvedValue([])
  mocks.createCompositeRoute.mockResolvedValue(route({}))
})

async function openModal(routes: CompositeModelRoute[] = []) {
  mocks.listCompositeRoutes.mockResolvedValue(routes)
  const wrapper = mount(CompositeRoutesModal, { props: { show: false, group: GROUP }, global: { stubs } })
  await wrapper.setProps({ show: true })
  await flushPromises()
  return wrapper
}

// Select 顺序：匹配方式、端点、目标平台、预览端点
const platformSelect = (wrapper: VueWrapper) => wrapper.findAll('form select')[2]

async function fillAndSubmit(wrapper: VueWrapper, publicModel: string, platform?: string) {
  await wrapper.findAll('input.combo')[0].setValue(publicModel)
  if (platform) await platformSelect(wrapper).setValue(platform)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
}

describe('CompositeRoutesModal', () => {
  it('offers Kimi, Zhipu GLM, and DeepSeek as route targets', () => {
    expect(CONCRETE_PLATFORM_OPTIONS.map((option) => option.value)).toEqual(
      expect.arrayContaining(['kimi', 'zhipu', 'deepseek'])
    )
  })

  it('loads routes on open and lists them sorted by priority then id', async () => {
    const wrapper = await openModal([
      route({ id: 3, public_model: 'late', priority: 200 }),
      route({ id: 2, public_model: 'second', priority: 10 }),
      route({ id: 1, public_model: 'first', priority: 10 })
    ])
    expect(mocks.listCompositeRoutes).toHaveBeenCalledWith(GROUP.id)
    expect(wrapper.text()).toContain('admin.groups.compositeRoutes.titleWithGroup')
    const rows = wrapper.findAll('tbody tr').map((row) => row.find('td div').text())
    expect(rows).toEqual(['first', 'second', 'late'])
  })

  it('shows the empty state when the group has no routes', async () => {
    const wrapper = await openModal()
    expect(wrapper.text()).toContain('admin.groups.compositeRoutes.empty')
  })

  it('creates a route with the expected payload and reloads the list', async () => {
    const wrapper = await openModal()
    await fillAndSubmit(wrapper, '  kimi-k2  ', 'kimi')
    expect(mocks.createCompositeRoute).toHaveBeenCalledWith(GROUP.id, {
      public_model: 'kimi-k2',
      match_type: 'exact',
      target_platform: 'kimi',
      upstream_model: '',
      endpoint: 'any',
      priority: 100,
      enabled: true,
      notes: ''
    })
    expect(mocks.showSuccess).toHaveBeenCalledWith('admin.groups.compositeRoutes.routeCreated')
    expect(mocks.listCompositeRoutes).toHaveBeenCalledTimes(2)
  })

  it('rejects an empty public model without calling the API', async () => {
    const wrapper = await openModal()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.createCompositeRoute).not.toHaveBeenCalled()
    expect(mocks.showError).toHaveBeenCalledWith('admin.groups.compositeRoutes.publicModelRequired')
  })

  it('updates the route being edited', async () => {
    mocks.updateCompositeRoute.mockResolvedValue(route({}))
    const wrapper = await openModal([route({ id: 5, public_model: 'glm', target_platform: 'zhipu', priority: 20 })])
    await wrapper.get('tbody button[title="common.edit"]').trigger('click')
    expect(wrapper.text()).toContain('admin.groups.compositeRoutes.editRoute')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.updateCompositeRoute).toHaveBeenCalledWith(
      GROUP.id,
      5,
      expect.objectContaining({ public_model: 'glm', target_platform: 'zhipu', priority: 20 })
    )
  })

  it('remembers the last saved target platform for the next new route', async () => {
    const wrapper = await openModal()
    expect((platformSelect(wrapper).element as HTMLSelectElement).value).toBe('openai')
    await fillAndSubmit(wrapper, 'kimi-k2', 'kimi')
    expect((platformSelect(wrapper).element as HTMLSelectElement).value).toBe('kimi')
    await fillAndSubmit(wrapper, 'kimi-k2-turbo')
    expect(mocks.createCompositeRoute).toHaveBeenLastCalledWith(
      GROUP.id,
      expect.objectContaining({ public_model: 'kimi-k2-turbo', target_platform: 'kimi' })
    )
  })

  it('starts a new session with the openai default after reopening', async () => {
    const wrapper = await openModal()
    await fillAndSubmit(wrapper, 'kimi-k2', 'kimi')
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await flushPromises()
    expect((platformSelect(wrapper).element as HTMLSelectElement).value).toBe('openai')
  })

  it('emits update:show=false when closed', async () => {
    const wrapper = await openModal()
    await wrapper.findAll('button').find((button) => button.text() === 'common.close')!.trigger('click')
    expect(wrapper.emitted('update:show')).toEqual([[false]])
  })
})
