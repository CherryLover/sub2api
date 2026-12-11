/* ==========================================================================
 * 模型级冷却（model-scoped cooldown）读取层
 * --------------------------------------------------------------------------
 * 账号级限流已不存在：429 / 502 / 529 只冷却 (账号, 模型)。唯一真相源：
 *   account.extra.model_rate_limits[<scope>]  —— 当前（含已过期未清理）冷却记录
 *   account.extra.last_cooldown_event          —— 最近一次冷却事件（过期后保留，仅展示）
 *   account.extra.model_throttle_last          —— 每个模型最近一次 429 / 502（过期保留，>24h 后端裁剪）
 * 冷却时长语义：429 按上游建议冷却；502/503/529 过载走默认冷却，上游建议只记录（retry_after_applied=false）。
 * 遗留列 rate_limit_reset_at / overload_until 恒为 null，前端不再读取。
 *
 * 本文件只做纯函数：解析、筛选、排序、格式化，零 i18n 依赖，方便单测。
 * ========================================================================== */

import type { Account, LastCooldownEvent, ModelCooldownRecord } from '@/types'

import { parseMs } from './cooldownTime'

export type { LastCooldownEvent, ModelCooldownRecord }

export interface ActiveCooldown {
  model: string
  untilMs: number
  record: ModelCooldownRecord
}

/**
 * 一次冷却的「上游建议 vs 实际采用」拆解：
 *   suggestedSeconds  上游建议的等待（retry-after 等）；没给 → null
 *   applied           建议是否被采用（429 采用；502/503/529 只记录）
 *   effectiveSeconds  实际冷却秒数；算不出 → null
 */
export interface CooldownDecision {
  suggestedSeconds: number | null
  /** 上游建议的来源（header:* / body:*）；上游没给为 null */
  source: string | null
  /** 明确走了默认冷却（source=default） */
  isDefault: boolean
  applied: boolean
  effectiveSeconds: number | null
}

/** 限流类别：决定配色与文案（429 限流 / 5xx 过载） */
export type ThrottleKind = 'rate_limit' | 'overload' | 'other'

/** 账号近期一次限流事件（按模型去重，取最新） */
export interface ThrottleEvent {
  model: string
  record: ModelCooldownRecord
  /** 发生时刻；未知为 NaN */
  atMs: number
  /** 冷却截止；未知为 NaN */
  untilMs: number
  active: boolean
}

/** 近期窗口：与后端 model_throttle_last 的裁剪周期一致 */
export const THROTTLE_RECENT_MS = 24 * 3600 * 1000

export const DEFAULT_COOLDOWN_SOURCE = 'default'

type AccountLike = Pick<Account, 'extra'> | null | undefined

/* ---------- 基础读取 ---------- */

const isRecord = (value: unknown): value is Record<string, unknown> =>
  value !== null && typeof value === 'object' && !Array.isArray(value)

export function readModelCooldowns(account: AccountLike): Record<string, ModelCooldownRecord> {
  const limits = account?.extra?.model_rate_limits
  return isRecord(limits) ? (limits as Record<string, ModelCooldownRecord>) : {}
}

export function readThrottleLast(account: AccountLike): Record<string, ModelCooldownRecord> {
  const last = account?.extra?.model_throttle_last
  return isRecord(last) ? (last as Record<string, ModelCooldownRecord>) : {}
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

/** 529 本身即「过载」；502/503 只有 reason 标了 _overloaded 才算，普通 5xx 只说状态码 */
const OVERLOAD_STATUS = 529
const OVERLOAD_REASON_SUFFIX = '_overloaded'

export function throttleKind(record: ModelCooldownRecord | null | undefined): ThrottleKind {
  const code = cooldownStatusCode(record)
  if (code === 429) return 'rate_limit'
  if (code === OVERLOAD_STATUS || (record?.reason ?? '').endsWith(OVERLOAD_REASON_SUFFIX)) return 'overload'
  return 'other'
}

const finiteSeconds = (value: unknown): number | null =>
  typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : null

/** 实际冷却：优先 cooldown_seconds，旧记录以 reset − limited 推算 */
function effectiveSeconds(record: ModelCooldownRecord | null | undefined): number | null {
  const explicit = finiteSeconds(record?.cooldown_seconds)
  if (explicit !== null) return explicit
  const span = parseMs(record?.rate_limit_reset_at) - parseMs(record?.rate_limited_at)
  return Number.isFinite(span) && span >= 0 ? Math.round(span / 1000) : null
}

/**
 * 上游建议 vs 实际冷却。旧记录没有 retry_after_applied：
 * 沿用旧语义 —— 有上游秒数即视为已采用。source=default 表示上游没给。
 */
export function cooldownDecision(record: ModelCooldownRecord | null | undefined): CooldownDecision {
  const rawSource = record?.retry_after_source || null
  const isDefault = rawSource === DEFAULT_COOLDOWN_SOURCE
  const suggestedSeconds = isDefault ? null : finiteSeconds(record?.retry_after_seconds)
  const applied = suggestedSeconds !== null && record?.retry_after_applied !== false
  return {
    suggestedSeconds,
    source: isDefault ? null : rawSource,
    isDefault,
    applied,
    effectiveSeconds: effectiveSeconds(record)
  }
}

/* ---------- 近期限流事件：model_throttle_last ∪ model_rate_limits ∪ last_cooldown_event ---------- */

function toEvent(model: string, record: ModelCooldownRecord | null | undefined, nowMs: number): ThrottleEvent {
  const untilMs = parseMs(record?.rate_limit_reset_at)
  return { model, record: record ?? {}, atMs: parseMs(record?.rate_limited_at), untilMs, active: untilMs > nowMs }
}

/**
 * 同一模型多处出现：冷却中的压过已过期的（旧冷却表可能没有发生时间）；
 * 同为冷却中或同为过期时取发生时间更晚的；再相同保留先到者。
 */
const newer = (a: ThrottleEvent | undefined, b: ThrottleEvent): ThrottleEvent => {
  if (!a) return b
  if (a.active !== b.active) return a.active ? a : b
  return b.atMs > a.atMs ? b : a
}

const isRecent = (event: ThrottleEvent, nowMs: number) => event.active || nowMs - event.atMs <= THROTTLE_RECENT_MS

/**
 * 每个模型最近一次限流，最新在前。旧后端没有 model_throttle_last 时，
 * 由当前冷却与最近事件拼出同样的形状 —— 调用方无需区分新旧数据。
 */
export function listThrottleEvents(account: AccountLike, nowMs: number): ThrottleEvent[] {
  const byModel = new Map<string, ThrottleEvent>()
  const add = (model: string, record: ModelCooldownRecord | null | undefined) => {
    if (model) byModel.set(model, newer(byModel.get(model), toEvent(model, record, nowMs)))
  }
  // 加入顺序即同一时刻的优先级：throttle_last > 最近事件 > 冷却表（信息由全到简）
  Object.entries(readThrottleLast(account)).forEach(([model, record]) => add(model, record))
  const last = readLastCooldownEvent(account)
  if (last?.model) add(last.model, last)
  Object.entries(readModelCooldowns(account)).forEach(([model, record]) => add(model, record))
  return [...byModel.values()]
    .filter((event) => isRecent(event, nowMs))
    .sort((a, b) => (b.atMs || 0) - (a.atMs || 0) || a.model.localeCompare(b.model))
}

/** 仍在冷却中的限流事件（账号列表只展示这些；到期即从结果中消失） */
export function listActiveThrottleEvents(account: AccountLike, nowMs: number): ThrottleEvent[] {
  return listThrottleEvents(account, nowMs).filter((event) => event.active)
}

/** 行级指纹：自动刷新据此判断冷却状态是否变化（extra 是对象，引用比较不可靠） */
export function cooldownFingerprint(account: AccountLike): string {
  const limits = readModelCooldowns(account)
  const parts = Object.keys(limits)
    .sort()
    .map((model) => `${model}@${limits[model]?.rate_limit_reset_at ?? ''}`)
  const last = readThrottleLast(account)
  const throttles = Object.keys(last)
    .sort()
    .map((model) => `${model}@${last[model]?.rate_limited_at ?? ''}`)
  const event = readLastCooldownEvent(account)
  return `${parts.join(',')}|${throttles.join(',')}|${event?.model ?? ''}@${event?.rate_limited_at ?? ''}`
}
