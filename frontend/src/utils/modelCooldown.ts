/* ==========================================================================
 * 模型级冷却（model-scoped cooldown）读取层
 * --------------------------------------------------------------------------
 * 账号级限流已不存在：429 / 502 / 529 只冷却 (账号, 模型)。唯一真相源：
 *   account.extra.model_rate_limits[<scope>]  —— 当前（含已过期未清理）冷却记录
 *   account.extra.last_cooldown_event          —— 最近一次冷却事件（过期后保留，仅展示）
 * 遗留列 rate_limit_reset_at / overload_until 恒为 null，前端不再读取。
 *
 * 本文件只做纯函数：解析、筛选、排序、格式化，零 i18n 依赖，方便单测。
 * ========================================================================== */

import type { Account, LastCooldownEvent, ModelCooldownRecord } from '@/types'

export type { LastCooldownEvent, ModelCooldownRecord }

export interface ActiveCooldown {
  model: string
  untilMs: number
  record: ModelCooldownRecord
}

/** 上游等待时间的可展示形态：isDefault=true 表示上游没给，走了默认 5s */
export interface CooldownWait {
  seconds: number | null
  source: string | null
  isDefault: boolean
}

export const DEFAULT_COOLDOWN_SOURCE = 'default'

type AccountLike = Pick<Account, 'extra'> | null | undefined

/* ---------- 基础读取 ---------- */

export function parseMs(value: string | null | undefined): number {
  const ts = Date.parse(value ?? '')
  return Number.isFinite(ts) ? ts : Number.NaN
}

const isRecord = (value: unknown): value is Record<string, unknown> =>
  value !== null && typeof value === 'object' && !Array.isArray(value)

export function readModelCooldowns(account: AccountLike): Record<string, ModelCooldownRecord> {
  const limits = account?.extra?.model_rate_limits
  return isRecord(limits) ? (limits as Record<string, ModelCooldownRecord>) : {}
}

export function readLastCooldownEvent(account: AccountLike): LastCooldownEvent | null {
  const event = account?.extra?.last_cooldown_event
  return isRecord(event) ? (event as LastCooldownEvent) : null
}

/* ---------- 活跃判定：reset_at 在未来才算冷却中 ---------- */

export function listActiveCooldowns(account: AccountLike, nowMs: number): ActiveCooldown[] {
  return Object.entries(readModelCooldowns(account))
    .map(([model, record]) => ({ model, untilMs: parseMs(record?.rate_limit_reset_at), record: record ?? {} }))
    .filter((item) => item.untilMs > nowMs)
    .sort((a, b) => a.untilMs - b.untilMs || a.model.localeCompare(b.model))
}

export function hasActiveModelCooldown(account: AccountLike, nowMs: number): boolean {
  return Object.values(readModelCooldowns(account)).some((record) => parseMs(record?.rate_limit_reset_at) > nowMs)
}

/* ---------- 语义提取 ---------- */

const REASON_STATUS = /(\d{3})/

/** 状态码：优先新字段 status_code，旧记录从 reason（upstream_429 / upstream_502_overloaded）里抠 */
export function cooldownStatusCode(record: ModelCooldownRecord | null | undefined): number | null {
  if (typeof record?.status_code === 'number' && record.status_code > 0) return record.status_code
  const match = REASON_STATUS.exec(record?.reason ?? '')
  return match ? Number(match[1]) : null
}

/** 等待时长：上游给了就用上游值；否则以 reset - limited 推算（旧记录 / 默认值） */
export function cooldownWait(record: ModelCooldownRecord | null | undefined): CooldownWait {
  const source = record?.retry_after_source || null
  const isDefault = source === DEFAULT_COOLDOWN_SOURCE
  if (typeof record?.retry_after_seconds === 'number' && !isDefault) {
    return { seconds: record.retry_after_seconds, source, isDefault }
  }
  const span = parseMs(record?.rate_limit_reset_at) - parseMs(record?.rate_limited_at)
  const seconds = Number.isFinite(span) && span >= 0 ? Math.round(span / 1000) : null
  return { seconds, source: isDefault ? null : source, isDefault }
}

/** 剩余时间的紧凑格式：秒级精度，冷却常只有 5s，分钟级的 formatCountdown 会显示成 0m */
export function formatRemaining(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '0s'
  const total = Math.ceil(ms / 1000)
  const d = Math.floor(total / 86400)
  const h = Math.floor((total % 86400) / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  if (d > 0) return `${d}d ${h}h`
  if (h > 0) return `${h}h ${String(m).padStart(2, '0')}m`
  if (m > 0) return `${m}m ${String(s).padStart(2, '0')}s`
  return `${s}s`
}

/** 行级指纹：自动刷新据此判断冷却状态是否变化（extra 是对象，引用比较不可靠） */
export function cooldownFingerprint(account: AccountLike): string {
  const limits = readModelCooldowns(account)
  const parts = Object.keys(limits)
    .sort()
    .map((model) => `${model}@${limits[model]?.rate_limit_reset_at ?? ''}`)
  const event = readLastCooldownEvent(account)
  return `${parts.join(',')}|${event?.model ?? ''}@${event?.rate_limited_at ?? ''}`
}
