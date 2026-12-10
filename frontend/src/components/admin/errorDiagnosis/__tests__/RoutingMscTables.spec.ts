import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, type DOMWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import { createI18n } from 'vue-i18n'

import zh from '@/i18n/locales/zh'
import RoutingDiagnosisPanel from '../RoutingDiagnosisPanel.vue'
import { groupAccountsDiagnosisFixture } from '@/components/admin/usage/__tests__/routingFixtures'
import { MSC_NOW, mscDiagnosisFixture } from './mscFixtures'

const { copyToClipboard } = vi.hoisted(() => ({ copyToClipboard: vi.fn() }))
vi.mock('@/composables/useClipboard', async () => {
  const { ref } = await import('vue')
  return { useClipboard: () => ({ copied: ref(false), copyToClipboard }) }
})

const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh } })
const global = { plugins: [i18n], stubs: { RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' } } }

function mountPanel(diagnosis = mscDiagnosisFixture) {
  return mount(RoutingDiagnosisPanel, { props: { diagnosis, statusCode: 502 }, global })
}

function checks(row: DOMWrapper<Element>, col: string): string {
  return row.get(`[data-test="col-${col}"] [data-test="check"]`).attributes('data-value') ?? ''
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date(MSC_NOW))
  copyToClipboard.mockReset()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('表一 · 分组账号逐项检查', () => {
  it('sorts tried accounts first and renders every check from backend checks', () => {
    const wrapper = mountPanel()
    const rows = wrapper.findAll('[data-test="routing-account-row"]')
    expect(rows.map((r) => r.attributes('data-stage'))).toEqual(['tried', 'tried', 'rejected', 'not_in_pool'])

    const g2 = rows[0]
    expect(g2.text()).toContain('g2')
    expect(g2.get('[data-test="account-platform"]').text()).toBe('openai')
    expect(checks(g2, 'status')).toBe('true')
    expect(checks(g2, 'quota-limited')).toBe('true')
    expect(checks(g2, 'quota-ok')).toBe('true')
    expect(g2.get('[data-test="quota-pct"]').text()).toBe('5h 42% · 7d 88%')
    expect(checks(g2, 'model')).toBe('true')
    expect(checks(g2, 'slot')).toBe('false')
    expect(g2.get('[data-test="slot-load"]').text()).toBe('4/4')
    expect(g2.get('[data-test="slot-waiting"]').text()).toBe('排队 2')
    expect(g2.get('[data-test="account-attempts"]').text()).toBe('#2')

    expect(checks(rows[2], 'model')).toBe('false')
    expect(rows[2].get('[data-test="col-model"] [data-test="check"]').attributes('title')).toBe('不支持模型 gpt-5.5')
    expect(checks(rows[3], 'status')).toBe('false')
    expect(rows[3].get('[data-test="col-status"] [data-test="check"]').attributes('title')).toContain('status=error')
    // 未冷却：冷却列退化为 ✓
    expect(checks(rows[2], 'cooldown')).toBe('true')

    expect(wrapper.get('[data-test="accounts-waiting"]').text()).toBe('网关排队 3')
    expect(wrapper.get('[data-test="accounts-cooling"]').text()).toBe('冷却中 2')
    expect(wrapper.find('[data-test="accounts-checks-inferred"]').exists()).toBe(false)
  })

  it('shows the model cooldown with reason, wait source and a live countdown', async () => {
    const wrapper = mountPanel()
    const cooldown = () => wrapper.findAll('[data-test="routing-account-row"]').map((r) => r.find('[data-test="col-cooldown"]'))

    expect(cooldown()[0].get('[data-test="cooldown-countdown"]').text()).toBe('剩 4m 05s')
    // 旧数据没有 retry_after_applied：沿用旧语义，视为按上游冷却
    expect(cooldown()[0].get('[data-test="cooldown-detail"]').text()).toBe('上游 502 过载 · 按上游 245s 冷却 · 响应头 retry-after')
    expect(cooldown()[1].get('[data-test="cooldown-countdown"]').text()).toBe('剩 5s')
    expect(cooldown()[1].get('[data-test="cooldown-detail"]').text()).toBe('上游 429 限流 · 默认冷却')

    vi.advanceTimersByTime(1000)
    await nextTick()
    expect(cooldown()[0].get('[data-test="cooldown-countdown"]').text()).toBe('剩 4m 04s')

    vi.advanceTimersByTime(5000)
    await nextTick()
    expect(cooldown()[1].get('[data-test="cooldown-countdown"]').text()).toBe('冷却已结束')
    expect(wrapper.get('[data-test="accounts-cooling"]').text()).toBe('冷却中 1')
  })

  it('infers checks for legacy records without checks and says so', () => {
    const wrapper = mountPanel(groupAccountsDiagnosisFixture)
    expect(wrapper.get('[data-test="accounts-checks-inferred"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="accounts-waiting"]').exists()).toBe(false)
    const rows = wrapper.findAll('[data-test="routing-account-row"]')
    // max-a：尝试过 = 关卡全过
    expect(checks(rows[0], 'status')).toBe('true')
    expect(checks(rows[0], 'quota-limited')).toBe('unknown')
    // max-c：5h 自动暂停
    expect(checks(rows[2], 'quota-limited')).toBe('true')
    expect(checks(rows[2], 'quota-ok')).toBe('false')
    // max-d：并发已满
    expect(checks(rows[3], 'slot')).toBe('false')
  })
})

describe('表二 · 尝试路径', () => {
  it('lists wait time, its source, the cooled model and the next action', () => {
    const wrapper = mountPanel()
    const items = wrapper.findAll('[data-test="routing-attempt-row"]')
    expect(items).toHaveLength(2)

    expect(items[0].get('[data-test="attempt-status"]').text()).toBe('上游 429')
    expect(items[0].get('[data-test="attempt-wait-text"]').text()).toBe('默认冷却')
    expect(items[0].find('[data-test="attempt-wait-source"]').exists()).toBe(false)
    expect(items[0].get('[data-test="attempt-next"]').text()).toBe('→ 换下一个')
    expect(items[0].find('[data-test="attempt-headers-toggle"]').exists()).toBe(false)

    expect(items[1].get('[data-test="attempt-kind"]').text()).toBe('上游错误')
    expect(items[1].get('[data-test="attempt-message"]').text()).toBe('server_is_overloaded')
    expect(items[1].get('[data-test="attempt-wait-text"]').text()).toBe('按上游 245s 冷却')
    expect(items[1].get('[data-test="attempt-wait-source"]').text()).toBe('响应头 retry-after')
    expect(items[1].get('[data-test="attempt-cooldown"]').text()).toContain('剩 4m 05s')
    // 冷却列带上游错误与建议 vs 实际：尝试记录无 reason，普通 502 不叫过载
    expect(items[1].get('[data-test="attempt-cooldown"] [data-test="cooldown-detail"]').text()).toBe(
      'gpt-5.5 · 上游 502 · 按上游 245s 冷却 · 响应头 retry-after'
    )
    expect(items[0].get('[data-test="attempt-cooldown"] [data-test="cooldown-detail"]').text()).toBe(
      'gpt-5.5 · 上游 429 限流 · 默认冷却'
    )
    expect(items[1].get('[data-test="attempt-next"]').text()).toBe('→ 放弃')
    expect(wrapper.get('[data-test="routing-attempt-final"]').text()).toContain('最终结局 · 返回客户端 502')
  })

  it('separates the upstream suggestion from the applied cooldown for overloads', () => {
    const attempts = mscDiagnosisFixture.attempts!.map((a) =>
      a.attempt === 2 ? { ...a, retry_after_applied: false, cooldown_seconds: 5 } : a
    )
    const wrapper = mountPanel({ ...mscDiagnosisFixture, attempts })
    const attempt = wrapper.findAll('[data-test="routing-attempt-row"]')[1]
    expect(attempt.get('[data-test="attempt-wait-text"]').text()).toBe('上游建议 245s（未采用） · 实际冷却 5s')
    const g2 = wrapper.findAll('[data-test="routing-account-row"]')[0]
    expect(g2.get('[data-test="cooldown-detail"]').text()).toBe(
      '上游 502 过载 · 上游建议 245s（未采用） · 实际冷却 5s · 响应头 retry-after'
    )
  })

  it('expands a row to the full upstream headers and copies them', async () => {
    const wrapper = mountPanel()
    expect(wrapper.find('[data-test="upstream-headers"]').exists()).toBe(false)

    const toggle = wrapper.get('[data-test="attempt-headers-toggle"]')
    expect(toggle.text()).toBe('响应头（3）')
    await toggle.trigger('click')

    const headers = wrapper.get('[data-test="upstream-headers"]')
    expect(headers.findAll('[data-test="header-row"]').map((r) => r.findAll('td').map((td) => td.text()).join(' '))).toEqual([
      'authorization [redacted]',
      'retry-after 245',
      'x-request-id req_abc'
    ])
    await headers.get('[data-test="headers-copy"]').trigger('click')
    expect(copyToClipboard).toHaveBeenCalledWith(
      'authorization: [redacted]\nretry-after: 245\nx-request-id: req_abc',
      '响应头已复制'
    )

    await wrapper.get('[data-test="attempt-headers-toggle"]').trigger('click')
    expect(wrapper.find('[data-test="upstream-headers"]').exists()).toBe(false)
  })
})
