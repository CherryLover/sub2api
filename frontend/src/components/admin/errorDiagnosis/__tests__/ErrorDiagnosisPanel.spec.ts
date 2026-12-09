import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'

import zh from '@/i18n/locales/zh'
import ErrorDiagnosisPanel from '../ErrorDiagnosisPanel.vue'
import type { OpsErrorLog } from '@/api/admin/ops'
import type { ErrorAttribution } from '@/types'
import { diagnosisFixture, groupAccountsDiagnosisFixture } from '@/components/admin/usage/__tests__/routingFixtures'

const { copyToClipboard } = vi.hoisted(() => ({ copyToClipboard: vi.fn() }))
vi.mock('@/composables/useClipboard', async () => {
  const { ref } = await import('vue')
  return { useClipboard: () => ({ copied: ref(false), copyToClipboard }) }
})

const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })
const global = { plugins: [i18n], stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } } }

function log(extra: Partial<OpsErrorLog> = {}): OpsErrorLog {
  return {
    id: 1,
    created_at: '2026-12-09T01:56:41Z',
    phase: 'upstream',
    type: '',
    error_owner: 'provider',
    error_source: 'upstream_http',
    severity: 'error',
    status_code: 502,
    platform: 'anthropic',
    model: 'claude-opus-5',
    resolved: false,
    client_request_id: '',
    request_id: 'req-9',
    message: 'upstream boom',
    user_email: '',
    account_name: '',
    group_name: '',
    ...extra
  } as OpsErrorLog
}

function mountPanel(row: OpsErrorLog) {
  return mount(ErrorDiagnosisPanel, { props: { log: row }, global })
}

const RAW = '{"type":"error","error":{"type":"rate_limit_error","message":"rate limited"}}'

function attribution(extra: Partial<ErrorAttribution> = {}): ErrorAttribution {
  return {
    category: 'upstream_rate_limit',
    rule: 'upstream_429',
    client_status: 429,
    upstream_status: 429,
    summary: '上游返回 429：rate limited',
    raw_response: RAW,
    ...extra
  }
}

beforeEach(() => {
  copyToClipboard.mockReset()
})

describe('ErrorDiagnosisPanel · 统一归因区', () => {
  it.each([
    ['upstream_rate_limit', '上游限流'],
    ['upstream_error', '上游异常'],
    ['gateway_no_account', '网关选号失败'],
    ['client_error', '客户端请求错误'],
    ['internal', '内部错误']
  ])('renders backend category %s as %s in the same slot', (category, label) => {
    const wrapper = mountPanel(log({ attribution: attribution({ category }) }))
    const card = wrapper.get('[data-test="error-attribution"]')
    expect(card.attributes('data-category')).toBe(category)
    expect(card.get('[data-test="attribution-category"]').text()).toBe(label)
    expect(card.get('[data-test="attribution-summary"]').text()).toBe('上游返回 429：rate limited')
    expect(card.find('[data-test="attribution-derived"]').exists()).toBe(false)
    // 归因区永远在展开区最顶部
    expect(wrapper.get('[data-test="error-diagnosis"]').element.firstElementChild).toBe(card.element)
  })

  it.each([
    ['client_error', '客户端请求错误', { phase: 'request', error_owner: 'client', status_code: 400 }],
    ['gateway_no_account', '网关选号失败', { phase: 'routing', error_owner: 'platform', status_code: 503 }],
    ['upstream_rate_limit', '上游限流', { phase: 'upstream', error_owner: 'provider', status_code: 429 }],
    ['upstream_error', '上游异常', { phase: 'upstream', error_owner: 'provider', status_code: 502 }],
    ['internal', '内部错误', { phase: 'internal', error_owner: 'platform', status_code: 500 }]
  ] as const)('infers %s from legacy fields when attribution is missing', (category, label, fields) => {
    const wrapper = mountPanel(log({ ...fields, attribution: null }))
    const card = wrapper.get('[data-test="error-attribution"]')
    expect(card.attributes('data-category')).toBe(category)
    expect(card.get('[data-test="attribution-category"]').text()).toBe(label)
    expect(card.get('[data-test="attribution-derived"]').text()).toContain('按旧字段推断')
    expect(card.get('[data-test="attribution-summary"]').text()).toBe('upstream boom')
  })

  it('shows client / upstream status codes, the rule label and its code', () => {
    const wrapper = mountPanel(log({ status_code: 429, attribution: attribution() }))
    const status = wrapper.get('[data-test="attribution-status"]').text()
    expect(status).toContain('客户端 429')
    expect(status).toContain('上游 429')
    expect(wrapper.get('[data-test="attribution-rule"]').text()).toBe('上游返回 429')
    expect(wrapper.get('[data-test="error-attribution"]').text()).toContain('upstream_429')
    expect(wrapper.get('[data-test="attribution-request-id"]').text()).toBe('请求 ID req-9')
  })

  it('translates routing reason codes used as rules and shows — for a missing upstream status', () => {
    const wrapper = mountPanel(log({
      status_code: 503,
      attribution: attribution({ category: 'gateway_no_account', rule: 'quota_auto_pause_5h', client_status: 503, upstream_status: null })
    }))
    expect(wrapper.get('[data-test="attribution-rule"]').text()).toBe('额度快用完自动暂停（5h）')
    expect(wrapper.get('[data-test="attribution-status"]').text()).toContain('上游 —')
  })

  it('pretty prints JSON raw responses and copies the original text', async () => {
    const wrapper = mountPanel(log({ attribution: attribution() }))
    expect(wrapper.get('[data-test="raw-content"]').text()).toContain('"message": "rate limited"')
    expect(wrapper.find('[data-test="raw-toggle"]').exists()).toBe(false)

    await wrapper.get('[data-test="attribution-copy"]').trigger('click')
    expect(copyToClipboard).toHaveBeenCalledTimes(1)
    expect(copyToClipboard).toHaveBeenCalledWith(RAW, '原始响应已复制')
  })

  it('collapses long raw responses and disables copy when there is nothing to copy', async () => {
    const long = Array.from({ length: 30 }, (_, i) => `line ${i}`).join('\n')
    const wrapper = mountPanel(log({ attribution: attribution({ raw_response: long }) }))
    const toggle = wrapper.get('[data-test="raw-toggle"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(wrapper.get('[data-test="raw-content"]').classes()).toContain('max-h-40')
    await toggle.trigger('click')
    expect(wrapper.get('[data-test="raw-toggle"]').attributes('aria-expanded')).toBe('true')
    expect(wrapper.get('[data-test="raw-content"]').classes()).not.toContain('max-h-40')

    const empty = mountPanel(log({ message: '', attribution: attribution({ raw_response: '' }) }))
    expect(empty.get('[data-test="attribution-copy"]').attributes('disabled')).toBeDefined()
    expect(empty.find('[data-test="raw-content"]').exists()).toBe(false)
  })
})

describe('ErrorDiagnosisPanel · 分组选号回退', () => {
  it('falls back to candidates when group_accounts is missing', () => {
    const wrapper = mountPanel(log({ phase: 'routing', error_owner: 'platform', status_code: 503, routing_diagnosis: diagnosisFixture }))
    expect(wrapper.findAll('[data-test="routing-account-row"]')).toHaveLength(4)
    expect(wrapper.find('[data-test="accounts-legacy-hint"]').exists()).toBe(true)
    expect(wrapper.get('[data-test="attribution-rule"]').text()).toBe('没有账号支持该模型')
    expect(wrapper.get('[data-test="raw-content"]').text()).toContain('filtered: model_not_supported=2')
  })

  it('derives the upstream status from the last failed attempt when attribution is missing', () => {
    const wrapper = mountPanel(log({ status_code: 503, routing_diagnosis: groupAccountsDiagnosisFixture }))
    expect(wrapper.get('[data-test="attribution-status"]').text()).toContain('上游 429')
    expect(wrapper.get('[data-test="error-attribution"]').attributes('data-category')).toBe('upstream_rate_limit')
    expect(wrapper.find('[data-test="accounts-legacy-hint"]').exists()).toBe(false)
  })
})
