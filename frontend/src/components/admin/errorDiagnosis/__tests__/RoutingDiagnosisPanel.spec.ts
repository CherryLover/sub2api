import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'

import zh from '@/i18n/locales/zh'
import RoutingDiagnosisPanel from '../RoutingDiagnosisPanel.vue'
import {
  attemptsDiagnosisFixture,
  diagnosisFixture,
  groupAccountsDiagnosisFixture
} from '@/components/admin/usage/__tests__/routingFixtures'

const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })
const global = { plugins: [i18n], stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } } }

function freezeNow(iso: string) {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date(iso))
}

afterEach(() => {
  vi.useRealTimers()
})

describe('RoutingDiagnosisPanel · 分组全量账号快照', () => {
  it('uses the backend summary for the funnel and sorts accounts by stage', () => {
    freezeNow('2026-12-09T09:35:00Z')
    const wrapper = mount(RoutingDiagnosisPanel, { props: { diagnosis: groupAccountsDiagnosisFixture, statusCode: 503 }, global })

    expect(wrapper.get('[data-test="routing-diagnosis-header"]').text()).toBe(
      '分组 Claude-Max（负载均衡）的 10 个账号按顺序检查，任意一关不过就排除'
    )
    const funnel = wrapper.get('[data-test="routing-funnel"]').text()
    for (const part of ['分组 10 个账号', '进池 5', '可承接 3', '尝试 2', '都试过仍失败 → 503']) {
      expect(funnel).toContain(part)
    }
    expect(wrapper.find('[data-test="accounts-legacy-hint"]').exists()).toBe(false)

    // 账号多于阈值：默认只看问题账号（隐藏唯一的 eligible）
    const rows = wrapper.findAll('[data-test="routing-account-row"]')
    expect(rows.map((r) => r.attributes('data-stage'))).toEqual([
      'tried', 'tried', 'rejected', 'rejected', 'not_in_pool', 'not_in_pool', 'not_in_pool', 'not_in_pool', 'not_in_pool'
    ])
    expect(rows[0].text()).toContain('max-a')
    expect(rows[0].text()).toContain('尝试失败')
    expect(rows[0].text()).toContain('#1')
    expect(rows[1].text()).toContain('#2')
    expect(rows[2].text()).toContain('5h 额度快用完，自动暂停')
    expect(rows[2].text()).toContain('25 分钟后')
    expect(rows[3].text()).toContain('并发已满')
    expect(rows[3].text()).toContain('5/5')
    expect(rows[4].text()).toContain('账号状态异常（status=error）')
    expect(rows[4].text()).toContain('上游 401 invalid x-api-key')
    expect(rows[5].text()).toContain('账号已停用')
    expect(rows[7].text()).toContain('约 3 小时后')
    expect(rows[8].text()).toContain('约 2 天后')
  })

  it('toggles between problem accounts and the full list', async () => {
    const wrapper = mount(RoutingDiagnosisPanel, { props: { diagnosis: groupAccountsDiagnosisFixture, statusCode: 503 }, global })
    const toggle = wrapper.get('[data-test="accounts-filter-toggle"]')
    expect(toggle.text()).toBe('显示全部 10 个')
    expect(toggle.attributes('aria-pressed')).toBe('true')

    await toggle.trigger('click')
    const rows = wrapper.findAll('[data-test="routing-account-row"]')
    expect(rows).toHaveLength(10)
    expect(rows[2].attributes('data-stage')).toBe('eligible')
    expect(rows[2].get('[data-test="account-reason"]').text()).toBe('—')
    expect(wrapper.get('[data-test="accounts-filter-toggle"]').text()).toBe('只看问题账号（9）')
  })

  it('renders the attempt timeline with error kind, upstream message and the final outcome', () => {
    const wrapper = mount(RoutingDiagnosisPanel, { props: { diagnosis: groupAccountsDiagnosisFixture, statusCode: 503 }, global })
    const items = wrapper.findAll('[data-test="routing-attempt-row"]')
    expect(items).toHaveLength(2)
    expect(items[0].text()).toContain('第 1 次')
    expect(items[0].get('[data-test="attempt-status"]').text()).toBe('上游 429')
    expect(items[0].get('[data-test="attempt-kind"]').text()).toBe('限流')
    expect(items[0].text()).toContain('820ms')
    expect(items[0].get('[data-test="attempt-next"]').text()).toBe('→ 换下一个')
    expect(items[0].get('[data-test="attempt-message"]').text()).toContain('per-minute rate limit')
    expect(items[1].get('[data-test="attempt-status"]').text()).toBe('网络错误 / 没有响应')
    expect(items[1].get('[data-test="attempt-kind"]').text()).toBe('超时')
    expect(items[1].text()).toContain('30.0s')
    expect(items[1].text()).toContain('放弃')
    expect(wrapper.get('[data-test="routing-attempt-final"]').text()).toContain('最终结局 · 返回客户端 503')
  })
})

describe('RoutingDiagnosisPanel · 旧数据回退到 candidates', () => {
  it('derives stages and the funnel from candidates when group_accounts is missing', () => {
    freezeNow('2026-11-11T09:00:00Z')
    const wrapper = mount(RoutingDiagnosisPanel, {
      props: { diagnosis: diagnosisFixture, statusCode: 503 },
      global
    })

    expect(wrapper.get('[data-test="routing-diagnosis-header"]').text()).toBe(
      '分组 Composite（负载均衡）的 4 个账号按顺序检查，任意一关不过就排除'
    )
    const funnel = wrapper.get('[data-test="routing-funnel"]').text()
    for (const part of ['分组 4 个账号', '进池 4', '可承接 0', '尝试 0', '没有可用账号 → 503']) {
      expect(funnel).toContain(part)
    }
    const rows = wrapper.findAll('[data-test="routing-account-row"]')
    expect(rows).toHaveLength(4)
    expect(rows.every((r) => r.attributes('data-stage') === 'rejected')).toBe(true)
    expect(rows[0].text()).toContain('模型列表里没有 gpt-6.1-sol')
    expect(rows[0].text()).toContain('需要改配置')
    expect(rows[2].text()).toContain('36 分钟后')
    expect(wrapper.find('[data-test="accounts-filter-toggle"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="accounts-legacy-hint"]').text()).toContain('旧数据只记录了候选池')

    expect(wrapper.find('[data-test="routing-attempts"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="routing-fix"]').text()).toContain('没有一个账号开放 gpt-6.1-sol')
    expect(wrapper.get('[data-test="routing-fix"] a').attributes('href')).toBe('/admin/accounts')
  })

  it('marks attempted candidates as tried and infers the error kind from the status code', () => {
    const wrapper = mount(RoutingDiagnosisPanel, { props: { diagnosis: attemptsDiagnosisFixture, statusCode: 503 }, global })
    const rows = wrapper.findAll('[data-test="routing-account-row"]')
    expect(rows.map((r) => r.attributes('data-stage'))).toEqual(['tried', 'tried'])
    expect(rows[0].text()).toContain('#1')

    const items = wrapper.findAll('[data-test="routing-attempt-row"]')
    expect(items[0].text()).toContain('biz-jianghongbo')
    expect(items[0].text()).toContain('上游 502')
    expect(items[0].text()).toContain('3.1s')
    expect(items[0].text()).toContain('换下一个')
    expect(items[0].get('[data-test="attempt-kind"]').text()).toBe('上游错误')
    expect(items[0].find('[data-test="attempt-message"]').exists()).toBe(false)
    expect(items[1].text()).toContain('放弃')
    const funnel = wrapper.get('[data-test="routing-funnel"]').text()
    expect(funnel).toContain('可承接 2')
    expect(funnel).toContain('都试过仍失败 → 503')
  })

  it('explains an empty pool and points to groups', () => {
    const wrapper = mount(RoutingDiagnosisPanel, {
      props: { diagnosis: { group_name: 'Composite', pool_size: 0, candidates: [], reason: 'empty_pool' }, statusCode: 503 },
      global
    })
    expect(wrapper.get('[data-test="routing-diagnosis-header"]').text()).toBe('分组 Composite 当时一个可用账号都没有，直接返回 503')
    expect(wrapper.find('[data-test="routing-accounts"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="routing-fix"] a').attributes('href')).toBe('/admin/groups')
  })

  it('falls back to "无选号记录" when diagnosis is null', () => {
    const wrapper = mount(RoutingDiagnosisPanel, { props: { diagnosis: null, statusCode: 502 }, global })
    expect(wrapper.get('[data-test="routing-diagnosis-empty"]').text()).toContain('无选号记录')
    expect(wrapper.find('[data-test="routing-accounts"]').exists()).toBe(false)
  })
})

describe('RoutingDiagnosisPanel · 部分快照', () => {
  const healthyCandidate = { account_id: 99, account_name: 'healthy-candidate', load_current: 0, load_max: 1 }

  it('shows the partial hint and keeps the full summary in the funnel', () => {
    const diagnosis = { ...groupAccountsDiagnosisFixture, group_accounts_partial: true }
    const wrapper = mount(RoutingDiagnosisPanel, { props: { diagnosis, statusCode: 503 }, global })
    expect(wrapper.get('[data-test="accounts-partial-hint"]').text()).toBe(
      '本条为部分快照，健康账号已省略（同一分组 30 秒内仅保存一份完整快照）'
    )
    expect(wrapper.find('[data-test="accounts-legacy-hint"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="routing-funnel"]').text()).toContain('分组 10 个账号')
  })

  it.each([[[]], [undefined]])('shows "healthy omitted" without falling back to candidates (group_accounts=%j)', (groupAccounts) => {
    const diagnosis = {
      ...groupAccountsDiagnosisFixture,
      candidates: [healthyCandidate],
      group_accounts: groupAccounts,
      group_accounts_partial: true
    }
    const wrapper = mount(RoutingDiagnosisPanel, { props: { diagnosis, statusCode: 503 }, global })
    expect(wrapper.findAll('[data-test="routing-account-row"]')).toHaveLength(0)
    expect(wrapper.text()).not.toContain('healthy-candidate')
    expect(wrapper.get('[data-test="accounts-partial-empty"]').text()).toBe('健康账号已省略')
    expect(wrapper.find('[data-test="accounts-partial-hint"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="accounts-legacy-hint"]').exists()).toBe(false)
    // 明细为空不等于分组为空：漏斗与标题仍按全量 summary
    expect(wrapper.get('[data-test="routing-funnel"]').text()).toContain('分组 10 个账号')
    expect(wrapper.get('[data-test="routing-diagnosis-header"]').text()).toContain('10 个账号')
  })
})
