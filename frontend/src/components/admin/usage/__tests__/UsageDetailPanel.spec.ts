import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'

import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import UsageDetailPanel from '../UsageDetailPanel.vue'
import type { AdminUsageLog } from '@/types'
import { loadBalanceInfoFixture } from './routingFixtures'

const createTestI18n = (locale: 'zh' | 'en' = 'zh') =>
  createI18n({ legacy: false, locale, messages: { zh, en } })

function makeRow(overrides: Partial<AdminUsageLog> = {}): AdminUsageLog {
  return {
    id: 101,
    user_id: 7,
    api_key_id: 5,
    account_id: 1,
    request_id: 'req-detail-101',
    model: 'claude-sonnet-4',
    inbound_endpoint: '/v1/messages',
    upstream_endpoint: '/v1/messages',
    session_id: 'sess-abc-123',
    group_id: 3,
    subscription_id: null,
    input_tokens: 1200,
    output_tokens: 350,
    cache_read_tokens: 8000,
    cache_creation_tokens: 1500,
    cache_creation_5m_tokens: 1000,
    cache_creation_1h_tokens: 500,
    input_cost: 0.0036,
    output_cost: 0.00525,
    cache_read_cost: 0.0024,
    cache_creation_cost: 0.005625,
    total_cost: 0.016875,
    actual_cost: 0.03375,
    rate_multiplier: 2,
    account_rate_multiplier: 1.5,
    long_context_billing_applied: false,
    billing_type: 0,
    stream: true,
    duration_ms: 2100,
    first_token_ms: 420,
    image_count: 0,
    image_size: null,
    image_input_size: null,
    image_output_size: null,
    image_size_source: null,
    image_size_breakdown: null,
    image_input_tokens: 0,
    image_input_cost: 0,
    image_output_tokens: 0,
    image_output_cost: 0,
    user_agent: 'claude-code/1.0',
    cache_ttl_overridden: false,
    created_at: '2026-12-03T02:00:00Z',
    api_key: { id: 5, name: 'dev-key' } as any,
    group: { id: 3, name: 'Anthropic' } as any,
    account: { id: 1, name: 'acc-1' },
    routing_info: null,
    request_metadata: null,
    ...overrides,
  }
}

describe('UsageDetailPanel', () => {
  it('renders full structured metadata, compact info, prompt preview, token/cost breakdown and routing trace', () => {
    const row = makeRow({
      routing_info: loadBalanceInfoFixture,
      request_metadata: {
        usage_log_id: 101,
        request_id: 'req-detail-101',
        is_compact: true,
        compact_mode: 'responses_compact',
        compact_session_key: 'cmp-sess-999',
        pre_compact_context_bytes: 120 * 1024,
        post_compact_context_bytes: 24 * 1024,
        message_count: 18,
        system_chars: 4200,
        tools_count: 12,
        tools_chars: 9800,
        request_body_bytes: 132 * 1024,
        prompt_preview: 'Please summarize our architecture discussion so far.',
        created_at: '2026-12-03T02:00:00Z',
      },
    })

    const wrapper = mount(UsageDetailPanel, {
      props: { row },
      global: { plugins: [createTestI18n('zh')] },
    })

    expect(wrapper.find('[data-test="usage-detail-metadata-empty"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="usage-detail-compact-badge"]').text()).toBe('压缩')

    const metaText = wrapper.get('[data-test="usage-detail-metadata"]').text()
    expect(metaText).toContain('responses_compact')
    expect(metaText).toContain('cmp-sess-999')
    expect(metaText).toContain('120.0 KB → 24.0 KB')
    expect(metaText).toContain('18')
    expect(metaText).toContain('4,200 字符')
    expect(metaText).toContain('12 个')
    expect(metaText).toContain('9,800 字符')
    expect(metaText).toContain('132.0 KB')
    expect(metaText).toContain('sess-abc-123')
    expect(metaText).toContain('/v1/messages')

    const promptText = wrapper.get('[data-test="usage-detail-prompt"]').text()
    expect(promptText).toContain('Please summarize our architecture discussion so far.')

    const tokenCostText = wrapper.get('[data-test="usage-detail-tokens-cost"]').text()
    expect(tokenCostText).toContain('输入 Token')
    expect(tokenCostText).toContain('1,200')
    expect(tokenCostText).toContain('输出 Token')
    expect(tokenCostText).toContain('350')
    expect(tokenCostText).toContain('缓存读取 Token')
    expect(tokenCostText).toContain('8,000')
    expect(tokenCostText).toContain('缓存创建 Token')
    expect(tokenCostText).toContain('1,500')
    expect(tokenCostText).toContain('缓存创建 (5m)')
    expect(tokenCostText).toContain('1,000')
    expect(tokenCostText).toContain('缓存创建 (1h)')
    expect(tokenCostText).toContain('500')
    expect(tokenCostText).toContain('11,050') // total tokens
    expect(tokenCostText).toContain('$0.033750') // actual cost
    expect(tokenCostText).toContain('$0.025313') // account cost: 0.016875 * 1.5

    expect(wrapper.find('[data-test="usage-detail-routing"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="routing-info"]').exists()).toBe(true)
  })

  it('shows 7-day retention fallback notice when request_metadata is missing', () => {
    const row = makeRow({
      request_metadata: null,
      routing_info: null,
    })

    const wrapper = mount(UsageDetailPanel, {
      props: { row },
      global: { plugins: [createTestI18n('zh')] },
    })

    expect(wrapper.get('[data-test="usage-detail-metadata-empty"]').text()).toContain('仅保留近 7 天')
    expect(wrapper.find('[data-test="usage-detail-prompt"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="usage-detail-routing"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="usage-detail-compact-badge"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="usage-detail-metadata"]').text()).toContain('sess-abc-123')
  })

  it('detects compact request via inbound_endpoint fallback when metadata is absent', () => {
    const row = makeRow({
      inbound_endpoint: '/v1/responses/compact',
      request_metadata: null,
    })

    const wrapper = mount(UsageDetailPanel, {
      props: { row },
      global: { plugins: [createTestI18n('en')] },
    })

    expect(wrapper.get('[data-test="usage-detail-compact-badge"]').text()).toBe('Compact')
  })

  it('respects showAccountBilling and showUpstreamEndpoint flags', () => {
    const row = makeRow({
      inbound_endpoint: '/v1/chat/completions',
      upstream_endpoint: '/v1/responses',
    })

    const wrapper = mount(UsageDetailPanel, {
      props: {
        row,
        showAccountBilling: false,
        showUpstreamEndpoint: false,
      },
      global: { plugins: [createTestI18n('zh')] },
    })

    expect(wrapper.get('[data-test="usage-detail-metadata"]').text()).not.toContain('/v1/responses')
    expect(wrapper.get('[data-test="usage-detail-tokens-cost"]').text()).not.toContain('账号计费')
  })

  it('defensively renders zero when optional numeric metadata fields are missing', () => {
    const row = makeRow({
      request_metadata: {
        usage_log_id: 101,
        is_compact: false,
        created_at: '2026-12-03T02:00:00Z',
      } as any,
    })

    const wrapper = mount(UsageDetailPanel, {
      props: { row },
      global: { plugins: [createTestI18n('zh')] },
    })

    const metaText = wrapper.get('[data-test="usage-detail-metadata"]').text()
    expect(metaText).toContain('0 字符')
    expect(metaText).toContain('0 个')
    expect(metaText).toContain('0 B')
  })
})
