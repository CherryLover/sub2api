import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import ModelCombobox from '../ModelCombobox.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

let unmount: (() => void) | undefined
afterEach(() => {
  unmount?.()
  unmount = undefined
  document.body.innerHTML = ''
})

const OPTIONS = [
  { value: 'group-alias', label: 'group-alias', fromGroup: true },
  { value: 'gpt-5', label: 'gpt-5', fromGroup: false },
  { value: 'gpt-5-mini', label: 'gpt-5-mini', fromGroup: false }
]

const open = async (modelValue = '') => {
  const wrapper = mount(ModelCombobox, { props: { modelValue, options: OPTIONS, placeholder: 'pick' } })
  unmount = () => wrapper.unmount()
  await wrapper.get('button').trigger('click')
  await nextTick()
  return { wrapper, dropdown: document.body.querySelector<HTMLElement>('.select-dropdown-portal')! }
}

const type = async (dropdown: HTMLElement, text: string) => {
  const input = dropdown.querySelector<HTMLInputElement>('.select-search-input')!
  input.value = text
  input.dispatchEvent(new Event('input'))
  await nextTick()
}

const labels = (dropdown: HTMLElement) =>
  [...dropdown.querySelectorAll('.select-option-label')].map((el) => el.textContent?.trim())

describe('ModelCombobox', () => {
  it('lists every option and tags group-account models', async () => {
    const { dropdown } = await open()
    expect(labels(dropdown)).toEqual(['group-alias', 'gpt-5', 'gpt-5-mini'])
    expect(dropdown.querySelectorAll('[role="option"]')[0].textContent).toContain(
      'admin.groups.compositeRoutes.groupModelTag'
    )
    expect(dropdown.querySelectorAll('[role="option"]')[1].textContent).not.toContain(
      'admin.groups.compositeRoutes.groupModelTag'
    )
  })

  it('filters by typed text and selects a listed model', async () => {
    const { wrapper, dropdown } = await open()
    await type(dropdown, 'mini')
    expect(labels(dropdown)).toEqual(['admin.groups.compositeRoutes.useCustomModel "mini"', 'gpt-5-mini'])

    ;(dropdown.querySelectorAll('[role="option"]')[1] as HTMLElement).click()
    expect(wrapper.emitted('update:modelValue')).toEqual([['gpt-5-mini']])
  })

  it('accepts a custom value that is not in the list', async () => {
    const { wrapper, dropdown } = await open()
    await type(dropdown, 'gpt-')
    ;(dropdown.querySelector('[role="option"]') as HTMLElement).click()
    expect(wrapper.emitted('update:modelValue')).toEqual([['gpt-']])
  })

  it('shows an existing custom value and clears to an empty string', async () => {
    const wrapper = mount(ModelCombobox, { props: { modelValue: 'legacy-model', options: OPTIONS } })
    unmount = () => wrapper.unmount()
    expect(wrapper.get('button').text()).toContain('legacy-model')

    await wrapper.get('.select-clear').trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([['']])
  })
})
