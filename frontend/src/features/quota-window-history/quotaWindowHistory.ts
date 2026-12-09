/* ==========================================================================
 * 周期明细纯计算层
 * --------------------------------------------------------------------------
 * 视图只负责渲染，所有「支持判定 / 满额折算 / 趋势序列 / 缩水判断 / 模型占比 /
 * 跳转参数」都在这里，便于单测锁定口径。
 * 满额折算口径与后端一致：peak_utilization >= 5 时 value / (peak / 100)。
 * ========================================================================== */

import type { RouteLocationRaw } from 'vue-router'
import type {
  Account,
  QuotaWindowHistoryRecord,
  QuotaWindowModelBreakdown,
  QuotaWindowType
} from '@/types'
import { formatDateLocalInput } from '@/utils/format'

export const QUOTA_WINDOW_TYPES: readonly QuotaWindowType[] = ['5h', '7d']
export const DEFAULT_QUOTA_WINDOW: QuotaWindowType = '5h'
export const QUOTA_WINDOW_HISTORY_LIMIT = 60
export const QUOTA_WINDOW_ROUTE_NAME = 'AdminAccountQuotaWindows'
/** 与后端一致：峰值利用率低于该值不做满额折算，避免放大低采样误差 */
export const FULL_EQUIVALENT_MIN_UTILIZATION = 5
/** 最新封存期满额折算低于历史中位数超过该比例，即提示疑似缩水 */
export const SHRINK_ALERT_RATIO = 0.15

type AccountKind = Pick<Account, 'platform' | 'type'>

/* ---------------------------------- 判定 --------------------------------- */

/** OpenAI OAuth、Anthropic OAuth / SetupToken 才有上游 5h/7d 百分比窗口 */
export function isQuotaWindowHistorySupported(account: AccountKind | null | undefined): boolean {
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

/* ---------------------------------- 折算 --------------------------------- */

export function estimateFullEquivalent(value: number, peakUtilization: number): number | null {
  if (!(peakUtilization >= FULL_EQUIVALENT_MIN_UTILIZATION)) return null
  return value / (peakUtilization / 100)
}

/** 优先采用后端估算；字段缺失时按同一口径本地补算 */
export function resolveFullEquivalentTokens(record: QuotaWindowHistoryRecord): number | null {
  if (record.estimated_full_tokens !== undefined) return record.estimated_full_tokens
  return estimateFullEquivalent(record.total_tokens, record.peak_utilization)
}

export function resolveFullEquivalentCost(record: QuotaWindowHistoryRecord): number | null {
  if (record.estimated_full_cost !== undefined) return record.estimated_full_cost
  return estimateFullEquivalent(record.total_cost, record.peak_utilization)
}

/* ---------------------------------- 趋势 --------------------------------- */

export interface QuotaWindowTrendPoint {
  windowEnd: string
  requests: number
  tokens: number
  fullTokens: number | null
  peakUtilization: number
  isActive: boolean
}

/** 接口按 window_end 倒序返回，趋势图需要时间正序 */
export function buildTrendPoints(items: QuotaWindowHistoryRecord[]): QuotaWindowTrendPoint[] {
  return [...items]
    .sort((a, b) => Date.parse(a.window_end) - Date.parse(b.window_end))
    .map((item) => ({
      windowEnd: item.window_end,
      requests: item.total_requests,
      tokens: item.total_tokens,
      fullTokens: resolveFullEquivalentTokens(item),
      peakUtilization: item.peak_utilization,
      isActive: item.status === 'active'
    }))
}

export function median(values: number[]): number | null {
  if (values.length === 0) return null
  const sorted = [...values].sort((a, b) => a - b)
  const mid = Math.floor(sorted.length / 2)
  return sorted.length % 2 === 1 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2
}

export interface FullEquivalentDrift {
  latest: number
  baseline: number
  deltaRatio: number
  isShrinking: boolean
  /** 参与基线的历史期数 */
  sampleSize: number
}

/**
 * 最新一期封存周期的满额折算 vs 此前封存周期的中位数。
 * 进行中的周期利用率仍在爬升，不参与比较。
 */
export function summarizeFullEquivalentDrift(points: QuotaWindowTrendPoint[]): FullEquivalentDrift | null {
  const settled = points.flatMap((p) => (!p.isActive && p.fullTokens !== null ? [p.fullTokens] : []))
  if (settled.length < 2) return null
  const latest = settled[settled.length - 1]
  const history = settled.slice(0, -1)
  const baseline = median(history)
  if (baseline === null || baseline <= 0) return null
  const deltaRatio = (latest - baseline) / baseline
  return {
    latest,
    baseline,
    deltaRatio,
    isShrinking: deltaRatio <= -SHRINK_ALERT_RATIO,
    sampleSize: history.length
  }
}

/* ---------------------------------- 模型 --------------------------------- */

export interface QuotaWindowModelRow extends QuotaWindowModelBreakdown {
  key: string
  /** 请求占比 0..1 */
  requestShare: number
}

export function buildModelRows(breakdown: QuotaWindowModelBreakdown[]): QuotaWindowModelRow[] {
  const totalRequests = breakdown.reduce((sum, item) => sum + item.requests, 0)
  return [...breakdown]
    .sort((a, b) => b.total_tokens - a.total_tokens || b.requests - a.requests)
    .map((item) => ({
      ...item,
      key: `${item.model}::${item.upstream_model ?? ''}`,
      requestShare: totalRequests > 0 ? item.requests / totalRequests : 0
    }))
}

/* ---------------------------------- 跳转 --------------------------------- */

/**
 * 使用记录页仅支持按日筛选（本地时区 YYYY-MM-DD），取覆盖整个窗口的日期区间。
 * window_end 是开区间，减 1ms 避免整点零时跨到次日；进行中周期截到当前时刻。
 */
export function buildUsageQuery(
  accountId: number,
  record: Pick<QuotaWindowHistoryRecord, 'window_start' | 'window_end'>,
  nowMs: number = Date.now()
): Record<string, string> {
  const endMs = Math.min(Date.parse(record.window_end) - 1, nowMs)
  const startMs = Date.parse(record.window_start)
  return {
    account_id: String(accountId),
    start_date: formatDateLocalInput(new Date(startMs)),
    end_date: formatDateLocalInput(new Date(Math.max(startMs, endMs)))
  }
}

/* ---------------------------------- 展示 --------------------------------- */

export function formatUtilization(value: number | null | undefined): string {
  if (value === null || value === undefined || !Number.isFinite(value)) return '-'
  return `${Math.round(value * 10) / 10}%`
}

export function formatShare(ratio: number): string {
  return `${(ratio * 100).toFixed(1)}%`
}

export function periodKey(record: Pick<QuotaWindowHistoryRecord, 'window_type' | 'window_end'>): string {
  return `${record.window_type}@${record.window_end}`
}

export interface QuotaWindowAccountOption {
  id: number
  name: string
  platform: string
  type: string
}

/** 下拉只列支持的账号；当前账号即便不支持也保留，保证选中态可见 */
export function buildAccountOptions(
  accounts: Array<Pick<Account, 'id' | 'name' | 'platform' | 'type'>>,
  current: QuotaWindowAccountOption | null
): QuotaWindowAccountOption[] {
  const options: QuotaWindowAccountOption[] = accounts
    .filter(isQuotaWindowHistorySupported)
    .map(({ id, name, platform, type }) => ({ id, name, platform, type }))
  if (current && !options.some((option) => option.id === current.id)) options.push(current)
  return options.sort((a, b) => a.name.localeCompare(b.name))
}
