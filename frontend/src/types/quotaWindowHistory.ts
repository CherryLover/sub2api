/* ==========================================================================
 * 账号 5h / 7d 配额周期历史（Account Quota Window History）
 * --------------------------------------------------------------------------
 * 与后端 GET /api/v1/admin/accounts/:id/quota-window-history 响应一一对应，
 * 字段口径见 backend/internal/service/account_quota_window_history.go。
 * ========================================================================== */

/** 窗口类型：5 小时 / 7 天 */
export type QuotaWindowType = '5h' | '7d'

/** 周期状态：active 进行中（实时聚合）/ settled 已封存 */
export type QuotaWindowStatus = 'active' | 'settled'

/** 单期按模型拆分的用量明细 */
export interface QuotaWindowModelBreakdown {
  model: string
  upstream_model?: string
  requests: number
  total_tokens: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_creation_tokens: number
  /** 账号口径费用 */
  cost: number
  /** 用户口径计费 */
  user_cost: number
}

/** 单期窗口记录（封存快照或当前期实时合并结果） */
export interface QuotaWindowHistoryRecord {
  /** 尚未落库的当前期为 0 */
  id: number
  account_id: number
  platform: string
  window_type: QuotaWindowType
  window_start: string
  window_end: string
  peak_utilization: number
  last_utilization: number
  pause_triggered: boolean
  total_requests: number
  total_tokens: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_creation_tokens: number
  total_cost: number
  total_user_cost: number
  model_breakdown: QuotaWindowModelBreakdown[]
  status: QuotaWindowStatus
  settled_at?: string | null
  created_at: string
  updated_at: string
  /** 峰值利用率 < 5% 时为 null */
  estimated_full_requests: number | null
  estimated_full_tokens: number | null
  estimated_full_cost: number | null
}

/** 查询接口返回体 */
export interface QuotaWindowHistoryResponse {
  account_id: number
  account_name: string
  platform: string
  account_type: string
  supported: boolean
  supported_windows: QuotaWindowType[]
  /** 按 window_end 倒序 */
  items: QuotaWindowHistoryRecord[]
}

export interface QuotaWindowHistoryQuery {
  window_type?: QuotaWindowType
  /** 1..100，后端默认 30 */
  limit?: number
}
