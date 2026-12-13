/* ==========================================================================
 * 周期明细「入口契约」：侧边栏 / 账号页 / 行菜单 / 路由表只依赖这里
 * --------------------------------------------------------------------------
 * 刻意零运行时依赖（不引 i18n / format），入口方被各种测试 mock 环境加载时
 * 不会把页面计算层的依赖链一并拖进去。
 *
 *   /admin/quota-windows?account=<id>&window=5h|7d      ← 唯一真实页面（按账号视图）
 *   /admin/quota-windows?view=models&range=24h&platform= ← 同页「按模型汇总」视图
 *   /admin/accounts/:id/quota-windows?window=...        ← 旧链接，重定向到上面
 * ========================================================================== */

import type { LocationQuery, RouteLocationRaw } from 'vue-router'
import type { Account, QuotaWindowType } from '@/types'

export const QUOTA_WINDOW_TYPES: readonly QuotaWindowType[] = ['5h', '7d']
export const DEFAULT_QUOTA_WINDOW: QuotaWindowType = '5h'
export const QUOTA_WINDOWS_PATH = '/admin/quota-windows'
export const QUOTA_WINDOW_ROUTE_NAME = 'AdminQuotaWindows'
/** 旧的「账号下钻」路由名：仍可 router.push，由路由表重定向到独立页 */
export const QUOTA_WINDOW_LEGACY_ROUTE_NAME = 'AdminAccountQuotaWindows'

/** OpenAI OAuth、Anthropic OAuth / SetupToken 才有上游 5h/7d 百分比窗口 */
export function isQuotaWindowHistorySupported(account: Pick<Account, 'platform' | 'type'> | null | undefined): boolean {
  if (!account) return false
  if (account.type === 'setup-token') return true
  return account.type === 'oauth' && (account.platform === 'openai' || account.platform === 'anthropic')
}

export function normalizeQuotaWindowType(raw: unknown): QuotaWindowType {
  const match = QUOTA_WINDOW_TYPES.find((type) => type === raw)
  return match ?? DEFAULT_QUOTA_WINDOW
}

/** URL 上的 ?account=：非正整数一律视为「未选择」(0) */
export function parseQuotaWindowAccountId(raw: unknown): number {
  const id = Number(Array.isArray(raw) ? raw[0] : raw)
  return Number.isInteger(id) && id > 0 ? id : 0
}

export function quotaWindowRoute(accountId: number, windowType?: QuotaWindowType): RouteLocationRaw {
  return {
    name: QUOTA_WINDOW_ROUTE_NAME,
    query: { account: String(accountId), window: normalizeQuotaWindowType(windowType) }
  }
}

/** 旧路由 → 独立页：保留原有 query（如 window），账号从路径参数挪到 ?account= */
export function redirectLegacyQuotaWindowRoute(to: {
  params: Record<string, unknown>
  query: LocationQuery
}): RouteLocationRaw {
  return {
    name: QUOTA_WINDOW_ROUTE_NAME,
    query: { ...to.query, account: String(to.params.id) }
  }
}

/* ------------------------------- 视图切换 -------------------------------- */

/** 页面两种视图：按账号（默认，?view 缺省）/ 按模型汇总（?view=models） */
export type QuotaWindowView = 'accounts' | 'models'
export const QUOTA_WINDOW_VIEWS: readonly QuotaWindowView[] = ['accounts', 'models']

export function parseQuotaWindowView(raw: unknown): QuotaWindowView {
  return (Array.isArray(raw) ? raw[0] : raw) === 'models' ? 'models' : 'accounts'
}

/** 切视图时丢掉另一视图的参数：按账号视图会自行选中第一个账号 */
export function quotaWindowViewRoute(view: QuotaWindowView, query: Record<string, string> = {}): RouteLocationRaw {
  const base = view === 'models' ? { view: 'models' } : {}
  return { name: QUOTA_WINDOW_ROUTE_NAME, query: { ...base, ...query } }
}
