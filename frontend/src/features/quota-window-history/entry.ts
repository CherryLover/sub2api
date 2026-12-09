/* ==========================================================================
 * 周期明细「入口契约」：账号页 / 行菜单只依赖这里
 * --------------------------------------------------------------------------
 * 刻意零运行时依赖（不引 i18n / format），入口方被各种测试 mock 环境加载时
 * 不会把页面计算层的依赖链一并拖进去。
 * ========================================================================== */

import type { RouteLocationRaw } from 'vue-router'
import type { Account, QuotaWindowType } from '@/types'

export const QUOTA_WINDOW_TYPES: readonly QuotaWindowType[] = ['5h', '7d']
export const DEFAULT_QUOTA_WINDOW: QuotaWindowType = '5h'
export const QUOTA_WINDOW_ROUTE_NAME = 'AdminAccountQuotaWindows'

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

export function quotaWindowRoute(accountId: number, windowType?: QuotaWindowType): RouteLocationRaw {
  return {
    name: QUOTA_WINDOW_ROUTE_NAME,
    params: { id: String(accountId) },
    query: { window: normalizeQuotaWindowType(windowType) }
  }
}
