import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'

import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import ErrorDiagnosisPanel from '../ErrorDiagnosisPanel.vue'
import type { OpsErrorLog } from '@/api/admin/ops'
import type { ErrorAttribution } from '@/types'
import { diagnosisFixture, groupAccountsDiagnosisFixture } from '@/components/admin/usage/__tests__/routingFixtures'

const { copyToClipboard, getRequestErrorDetail } = vi.hoisted(() => ({
  copyToClipboard: vi.fn(),
  getRequestErrorDetail: vi.fn()
}))
vi.mock('@/api/admin/ops', () => ({ getRequestErrorDetail }))
vi.mock('@/composables/useClipboard', async () => {
  const { ref } = await import('vue')
  return { useClipboard: () => ({ copied: ref(false), copyToClipboard }) }
})

const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh, en } })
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
  // 默认详情拉取失败：组件停在列表数据上
  getRequestErrorDetail.mockReset().mockRejectedValue(new Error('offline'))
  i18n.global.locale.value = 'zh'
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
      attribution: attribution({ category: 'gateway_no_account', rule: 'model_not_supported', client_status: 503, upstream_status: null })
    }))
    expect(wrapper.get('[data-test="attribution-rule"]').text()).toBe('没有账号支持该模型')
    expect(wrapper.get('[data-test="attribution-status"]').text()).toContain('上游 —')
  })

  it.each([
    ['quota_auto_pause_5h', '5h 额度快用完，账号自动暂停'],
    ['upstream_overloaded', '上游过载'],
    ['upstream_4xx', '上游返回 4xx'],
    ['request_too_large', '请求体过大（413）'],
    ['internal_error', '网关内部错误']
  ])('labels backend rule %s as %s', (rule, label) => {
    const wrapper = mountPanel(log({ attribution: attribution({ rule }) }))
    expect(wrapper.get('[data-test="attribution-rule"]').text()).toBe(label)
  })

  it('keeps the Chinese summary in zh and shows only the error body in en', () => {
    const row = log({ attribution: attribution({ summary: '上游限流（upstream_429）：rate limited' }) })
    expect(mountPanel(row).get('[data-test="attribution-summary"]').text()).toBe('上游限流（upstream_429）：rate limited')

    i18n.global.locale.value = 'en'
    const wrapper = mountPanel(row)
    expect(wrapper.get('[data-test="attribution-category"]').text()).toBe('Upstream rate limited')
    expect(wrapper.get('[data-test="attribution-rule"]').text()).toBe('Upstream returned 429')
    expect(wrapper.get('[data-test="attribution-summary"]').text()).toBe('rate limited')

    // 摘要只有「标签（规则码）」头、没有错误正文：英文界面不再重复标题
    const headOnly = mountPanel(log({ attribution: attribution({ summary: '网关内部错误（internal_error）' }) }))
    expect(headOnly.find('[data-test="attribution-summary"]').exists()).toBe(false)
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

  it.each(['upstream_auth', 'upstream_forbidden'])('has a label ready for future rule %s', (rule) => {
    const wrapper = mountPanel(log({ attribution: attribution({ rule }) }))
    expect(wrapper.get('[data-test="attribution-rule"]').text()).not.toBe(rule)
  })

  it('shows an unknown rule code as is', () => {
    const wrapper = mountPanel(log({ attribution: attribution({ rule: 'upstream_brand_new' }) }))
    expect(wrapper.get('[data-test="attribution-rule"]').text()).toBe('upstream_brand_new')
  })
})

// 每个用例用不同的 id：详情结果按 id 缓存在模块级
describe('ErrorDiagnosisPanel · 展开拉详情', () => {
  const FULL = '{"type":"error","error":{"type":"overloaded_error","message":"full upstream body"}}'

  function detailOf(row: OpsErrorLog, extra: Record<string, unknown> = {}) {
    return { ...row, error_body: '', is_business_limited: false, ...extra }
  }

  it('renders the list row while loading, then replaces it with the detail', async () => {
    const row = log({ id: 42, attribution: attribution({ raw_response: '' }), routing_diagnosis: null })
    getRequestErrorDetail.mockResolvedValueOnce(detailOf(row, {
      attribution: attribution({ raw_response: FULL }),
      routing_diagnosis: groupAccountsDiagnosisFixture
    }))
    const wrapper = mountPanel(row)
    expect(getRequestErrorDetail).toHaveBeenCalledWith(42)
    expect(wrapper.get('[data-test="diagnosis-loading"]').text()).toContain('正在加载完整详情')
    expect(wrapper.get('[data-test="raw-content"]').text()).toBe('upstream boom')

    await flushPromises()
    expect(wrapper.find('[data-test="diagnosis-loading"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="diagnosis-error"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="raw-content"]').text()).toContain('"message": "full upstream body"')
    expect(wrapper.findAll('[data-test="routing-account-row"]').length).toBeGreaterThan(0)
    expect(wrapper.find('[data-test="accounts-legacy-hint"]').exists()).toBe(false)
  })

  it('does not flag list-only candidates as legacy data while loading', () => {
    getRequestErrorDetail.mockReturnValueOnce(new Promise(() => {}))
    const wrapper = mountPanel(log({ id: 43, routing_diagnosis: diagnosisFixture }))
    expect(wrapper.findAll('[data-test="routing-account-row"]')).toHaveLength(4)
    expect(wrapper.find('[data-test="accounts-legacy-hint"]').exists()).toBe(false)
  })

  it('caches the detail per id across re-expansions', async () => {
    const row = log({ id: 44 })
    getRequestErrorDetail.mockResolvedValue(detailOf(row, { attribution: attribution({ raw_response: FULL }) }))
    mountPanel(row).unmount()
    await flushPromises()
    const again = mountPanel(row)
    await flushPromises()
    expect(getRequestErrorDetail).toHaveBeenCalledTimes(1)
    expect(again.get('[data-test="raw-content"]').text()).toContain('full upstream body')
  })

  it('keeps the list data on failure and retries on demand', async () => {
    const row = log({ id: 45, attribution: attribution({ raw_response: 'rate limited' }) })
    const wrapper = mountPanel(row)
    await flushPromises()
    expect(wrapper.get('[data-test="diagnosis-error"]').text()).toContain('详情加载失败')
    expect(wrapper.get('[data-test="raw-content"]').text()).toBe('rate limited')

    getRequestErrorDetail.mockResolvedValueOnce(detailOf(row, { attribution: attribution({ raw_response: FULL }) }))
    await wrapper.get('[data-test="diagnosis-retry"]').trigger('click')
    await flushPromises()
    expect(getRequestErrorDetail).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-test="diagnosis-error"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="raw-content"]').text()).toContain('full upstream body')
  })
})

describe('ErrorDiagnosisPanel · 分组选号回退', () => {
  it('falls back to candidates when group_accounts is missing', async () => {
    const wrapper = mountPanel(log({ id: 46, phase: 'routing', error_owner: 'platform', status_code: 503, routing_diagnosis: diagnosisFixture }))
    await flushPromises()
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
