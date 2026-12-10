/**
 * AccountActionMenu —— 模型冷却/临时不可调度到期后「恢复状态」入口自行隐藏
 *
 * 与 AccountStatusIndicator 同一个根因：这些状态靠 `now > *_at` 惰性判定，
 * new Date() 不是响应式依赖，菜单打开期间跨过 reset 时刻不会重算。
 */
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import AccountActionMenu from '../AccountActionMenu.vue'
import { NOW_TICK_INTERVAL_MS, _resetNowTick } from '@/composables/useNowTick'
import type { Account } from '@/types'

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key,
    }),
  }
})

const T0 = Date.UTC(2026, 7, 23, 10, 0, 0)
const at = (offsetMs: number) => new Date(T0 + offsetMs).toISOString()

function makeAccount(overrides: Partial<Account>): Account {
  return {
    id: 1,
    name: 'test-account',
    platform: 'openai',
    type: 'apikey',
    proxy_id: null,
    concurrency: 3,
    priority: 50,
    status: 'active',
    error_message: null,
    last_used_at: null,
    expires_at: null,
    auto_pause_on_expired: false,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    schedulable: true,
    rate_limited_at: null,
    rate_limit_reset_at: null,
    overload_until: null,
    temp_unschedulable_until: null,
    temp_unschedulable_reason: null,
    session_window_start: null,
    session_window_end: null,
    session_window_status: null,
    ...overrides,
  } as Account
}

const anchorRect = new DOMRect(100, 100, 24, 24)
const bodyText = () => document.body.textContent ?? ''

describe('AccountActionMenu 状态到期', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(T0)
    _resetNowTick()
  })

  afterEach(() => {
    _resetNowTick()
    vi.useRealTimers()
  })

  it.each([
    ['temp_unschedulable_until', { temp_unschedulable_until: at(1_000) }],
    [
      'model_rate_limits',
      {
        extra: {
          model_rate_limits: {
            'claude-sonnet-4-5': { rate_limit_reset_at: at(1_000) },
          },
        },
      },
    ],
  ])('%s 到期后「恢复状态」入口自行消失', async (_label, overrides) => {
    const wrapper = mount(AccountActionMenu, {
      props: { show: true, account: makeAccount(overrides as Partial<Account>), anchorRect },
      attachTo: document.body,
    })

    expect(bodyText()).toContain('admin.accounts.recoverState')

    vi.advanceTimersByTime(NOW_TICK_INTERVAL_MS)
    await nextTick()

    expect(bodyText()).not.toContain('admin.accounts.recoverState')

    wrapper.unmount()
  })

  it('账号级 rate_limit_reset_at / overload_until 已废弃，不再触发「恢复状态」', () => {
    const wrapper = mount(AccountActionMenu, {
      props: {
        show: true,
        account: makeAccount({ rate_limit_reset_at: at(60_000), overload_until: at(60_000) }),
        anchorRect,
      },
      attachTo: document.body,
    })

    expect(bodyText()).not.toContain('admin.accounts.recoverState')
    expect(bodyText()).not.toContain('admin.accounts.modelCooldown.clearAction')

    wrapper.unmount()
  })

  it('模型冷却中显示「清除模型冷却」并发出事件，到期后自行消失', async () => {
    const account = makeAccount({
      extra: { model_rate_limits: { 'gpt-5': { rate_limit_reset_at: at(1_000) } } },
    })
    const wrapper = mount(AccountActionMenu, {
      props: { show: true, account, anchorRect },
      attachTo: document.body,
    })

    const button = document.body.querySelector('[data-testid="account-menu-clear-model-cooldown"]') as HTMLButtonElement
    expect(button?.textContent).toContain('admin.accounts.modelCooldown.clearAction')
    button.click()
    await nextTick()
    expect(wrapper.emitted('clear-model-cooldown')?.[0]).toEqual([account])

    vi.advanceTimersByTime(NOW_TICK_INTERVAL_MS)
    await nextTick()
    expect(bodyText()).not.toContain('admin.accounts.modelCooldown.clearAction')

    wrapper.unmount()
  })

  it('status=error 的账号不受心跳影响，「恢复状态」始终可见', async () => {
    const wrapper = mount(AccountActionMenu, {
      props: { show: true, account: makeAccount({ status: 'error' }), anchorRect },
      attachTo: document.body,
    })

    expect(bodyText()).toContain('admin.accounts.recoverState')

    vi.advanceTimersByTime(NOW_TICK_INTERVAL_MS * 10)
    await nextTick()

    expect(bodyText()).toContain('admin.accounts.recoverState')

    wrapper.unmount()
  })
})


describe('monthly quota reset menu', () => {
  it.each([['apikey', 100, true], ['upstream', 100, false], ['bedrock', 100, true], ['service_account', 100, true], ['oauth', 100, false], ['apikey', 0, false]])('%s monthly=%s visible=%s', (type, limit, visible) => {
    const account = makeAccount({ type: type as Account['type'], quota_monthly_limit: limit as number })
    const wrapper = mount(AccountActionMenu, { props: { show: true, account, anchorRect }, attachTo: document.body })
    expect(bodyText().includes('admin.accounts.resetQuota')).toBe(visible)
    wrapper.unmount()
  })
})
