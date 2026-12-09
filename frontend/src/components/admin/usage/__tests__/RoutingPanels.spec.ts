import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'

import zh from '@/i18n/locales/zh'
import RoutingInfoPanel from '../RoutingInfoPanel.vue'
import type { AdminUsageLog } from '@/types'
import { loadBalanceInfoFixture, switchedInfoFixture } from './routingFixtures'

// 失败请求的 RoutingDiagnosisPanel 已迁到 components/admin/errorDiagnosis，单测随之迁移
const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })
const global = { plugins: [i18n], stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } } }

describe('RoutingInfoPanel', () => {
  const row = {
    id: 1,
    api_key_id: 5,
    api_key: { id: 5, name: 'jiangjiwei' },
    group: { id: 3, name: 'Composite' },
    account: { id: 1, name: 'g1.jacobs' },
    model: 'gpt-6.1-sol',
    first_token_ms: 1810,
    duration_ms: 2650
  } as unknown as AdminUsageLog

  it('renders the chain with candidates sorted by load and the chosen one highlighted', () => {
    const wrapper = mount(RoutingInfoPanel, { props: { info: loadBalanceInfoFixture, row }, global })
    const chain = wrapper.get('[data-test="routing-chain"]').text()
    expect(chain).toContain('jiangjiwei')
    expect(chain).toContain('Composite')
    expect(chain).toContain('负载均衡')
    const cands = wrapper.findAll('[data-test="routing-candidate"]')
    expect(cands.map((c) => c.attributes('data-chosen'))).toEqual(['true', 'false', 'false'])
    expect(cands[0].text()).toContain('g1.jacobs')
    expect(cands[0].text()).toContain('负载 3/10 · 选中')
    expect(cands[1].text()).toContain('比它忙')
    expect(cands[2].text()).toContain('跳过')
    expect(wrapper.get('[data-test="routing-why"]').text()).toContain('g1.jacobs 当时最闲（3/10）')
    expect(wrapper.find('[data-test="routing-info-attempts"]').exists()).toBe(false)
  })

  it('shows the attempt trail when the request switched accounts', () => {
    const wrapper = mount(RoutingInfoPanel, { props: { info: switchedInfoFixture, row }, global })
    const attempts = wrapper.findAll('[data-test="routing-info-attempt"]')
    expect(attempts).toHaveLength(2)
    expect(attempts[0].text()).toBe('第 1 次 · g1.jacobs · 上游 502（8.2s 后失败）')
    expect(attempts[1].text()).toBe('第 2 次 · biz-jianghongbo · 成功')
    expect(wrapper.get('[data-test="routing-info-attempts"]').text()).toContain('耽误了 8.2s')
  })

  it('shows "无选号记录" when routing info is missing', () => {
    const wrapper = mount(RoutingInfoPanel, { props: { info: null, row }, global })
    expect(wrapper.get('[data-test="routing-info-empty"]').text()).toContain('无选号记录')
  })
})
