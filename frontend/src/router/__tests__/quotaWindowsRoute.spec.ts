import { describe, expect, it } from 'vitest'
import router from '@/router'

/* 周期明细：独立页 + 旧账号下钻路由重定向 */
describe('quota windows routes', () => {
  it('registers the standalone page with admin metadata', () => {
    const route = router.getRoutes().find((item) => item.name === 'AdminQuotaWindows')

    expect(route).toMatchObject({
      path: '/admin/quota-windows',
      meta: {
        requiresAuth: true,
        requiresAdmin: true,
        titleKey: 'admin.accounts.quotaWindowHistory.title'
      }
    })
  })

  it('keeps AdminAccountQuotaWindows as a redirect to ?account=<id>', () => {
    const legacy = router.getRoutes().find((item) => item.name === 'AdminAccountQuotaWindows')
    expect(legacy?.path).toBe('/admin/accounts/:id(\\d+)/quota-windows')

    const resolved = router.resolve({ name: 'AdminAccountQuotaWindows', params: { id: '7' }, query: { window: '7d' } })
    const redirect = legacy?.redirect
    expect(typeof redirect).toBe('function')
    const target = (redirect as unknown as (to: typeof resolved) => unknown)(resolved)
    expect(target).toEqual({ name: 'AdminQuotaWindows', query: { window: '7d', account: '7' } })
    expect(router.resolve(target as Parameters<typeof router.resolve>[0]).fullPath).toBe(
      '/admin/quota-windows?window=7d&account=7'
    )
  })
})
