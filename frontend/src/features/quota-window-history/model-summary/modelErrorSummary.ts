/* ==========================================================================
 * 「按模型汇总」视图：接口 + 纯计算层
 * --------------------------------------------------------------------------
 *   GET /admin/ops/model-error-summary?since=&until=&platform=
 *
 * 后端口径（见 backend service/ops_model_error_summary.go）：
 *   一模型一行，只统计带 account_id 的上游错误；429 / 5xx / 其他三档；
 *   「无可用账号」(调度失败、没落到账号) 单独计数，不进 total。
 * URL 即状态：?view=models&range=1h|6h|24h|7d&platform=<p>
 * ========================================================================== */

import { apiClient } from '@/api/client'

export interface ModelErrorAccount {
  account_id: number
  account_name: string
  platform: string
  total: number
  /** 状态码 → 次数（JSON 键是字符串） */
  status_counts: Record<string, number>
  last_at: string
  last_message: string
  cooling_down: boolean
  cooldown_until?: string
}

export interface ModelErrorItem {
  model: string
  total: number
  account_count: number
  count_429: number
  count_5xx: number
  count_other: number
  no_account_count: number
  last_at: string | null
  accounts: ModelErrorAccount[]
}

export interface ModelErrorSummary {
  since: string
  until: string
  truncated: boolean
  models: ModelErrorItem[]
}

export interface ModelErrorSummaryParams {
  since: string
  until: string
  platform?: string
}

export async function fetchModelErrorSummary(params: ModelErrorSummaryParams): Promise<ModelErrorSummary> {
  const { data } = await apiClient.get<ModelErrorSummary>('/admin/ops/model-error-summary', { params })
  return data
}

/* -------------------------------- 时间范围 -------------------------------- */

export type ModelErrorRange = '1h' | '6h' | '24h' | '7d'
export const MODEL_ERROR_RANGES: readonly ModelErrorRange[] = ['1h', '6h', '24h', '7d']
export const DEFAULT_MODEL_ERROR_RANGE: ModelErrorRange = '24h'

const HOUR_MS = 3600_000
const RANGE_MS: Record<ModelErrorRange, number> = { '1h': HOUR_MS, '6h': 6 * HOUR_MS, '24h': 24 * HOUR_MS, '7d': 168 * HOUR_MS }

export function parseModelErrorRange(raw: unknown): ModelErrorRange {
  const value = Array.isArray(raw) ? raw[0] : raw
  return MODEL_ERROR_RANGES.find((range) => range === value) ?? DEFAULT_MODEL_ERROR_RANGE
}

export function parseModelErrorPlatform(raw: unknown): string {
  const value = Array.isArray(raw) ? raw[0] : raw
  return typeof value === 'string' ? value.trim() : ''
}

/** since / until 在同一时刻算出，避免两次 Date.now() 让跨度略超 7d */
export function buildModelErrorParams(range: ModelErrorRange, platform: string, nowMs: number): ModelErrorSummaryParams {
  const params: ModelErrorSummaryParams = {
    since: new Date(nowMs - RANGE_MS[range]).toISOString(),
    until: new Date(nowMs).toISOString()
  }
  if (platform) params.platform = platform
  return params
}

/** 视图 query：默认值不写进 URL，保持链接干净 */
export function modelErrorQuery(range: ModelErrorRange, platform: string): Record<string, string> {
  const query: Record<string, string> = {}
  if (range !== DEFAULT_MODEL_ERROR_RANGE) query.range = range
  if (platform) query.platform = platform
  return query
}

/* -------------------------------- 表格计算 -------------------------------- */

/** 主表排序：错误总数倒序 → 无可用账号倒序 → 模型名（与后端一致，前端再兜一次） */
export function sortModelErrors(items: readonly ModelErrorItem[]): ModelErrorItem[] {
  return [...items].sort(
    (a, b) => b.total - a.total || b.no_account_count - a.no_account_count || a.model.localeCompare(b.model)
  )
}

export type StatusTone = 'rate_limit' | 'server' | 'other'

export interface StatusBadge {
  code: string
  count: number
  tone: StatusTone
}

export function statusTone(code: number): StatusTone {
  if (code === 429) return 'rate_limit'
  return code >= 500 ? 'server' : 'other'
}

/** 状态码徽标：次数倒序，次数相同按状态码升序 */
export function statusBadges(counts: Record<string, number> | null | undefined): StatusBadge[] {
  return Object.entries(counts ?? {})
    .map(([code, count]) => ({ code, count, tone: statusTone(Number(code)) }))
    .sort((a, b) => b.count - a.count || Number(a.code) - Number(b.code))
}

/** 冷却剩余毫秒；未冷却 / 已到期 / 时间非法一律 0 */
export function cooldownRemainingMs(account: Pick<ModelErrorAccount, 'cooling_down' | 'cooldown_until'>, nowMs: number): number {
  if (!account.cooling_down || !account.cooldown_until) return 0
  const until = Date.parse(account.cooldown_until)
  return Number.isFinite(until) ? Math.max(0, until - nowMs) : 0
}
