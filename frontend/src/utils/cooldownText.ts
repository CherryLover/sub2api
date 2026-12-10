/* ==========================================================================
 * 冷却文案的唯一实现：上游错误 · 上游建议 · 实际冷却
 * --------------------------------------------------------------------------
 * 账号页通知、周期明细「限流情况」、错误诊断两张表共用，保证同一条冷却
 * 在任何地方读起来一样：
 *   上游 502 过载 · 上游建议 305s（未采用）· 实际冷却 5s
 *   上游 429 限流 · 按上游 30s 冷却
 * 纯函数，t 由调用方注入；判定逻辑在 modelCooldown.ts#cooldownDecision。
 * ========================================================================== */
import type { ModelCooldownRecord } from '@/types'

import { cooldownDecision, cooldownStatusCode, throttleKind } from './modelCooldown'

type Translate = (key: string, params?: Record<string, unknown>) => string

const NS = 'admin.accounts.modelCooldown.text'

/** 实际冷却与上游建议相差 ≤1s 视为同一个值（reset − limited 推算有取整误差） */
const SAME_SECONDS_TOLERANCE = 1

/* ---------- 上游错误：上游 429 限流 / 上游 502 过载 / 上游 500 / 原始 reason ---------- */

const KIND_KEY = { rate_limit: 'rateLimit', overload: 'overload', other: 'status' } as const

export function throttleReasonLabel(t: Translate, record: ModelCooldownRecord | null | undefined): string {
  const code = cooldownStatusCode(record)
  if (code === null) return record?.reason ?? ''
  return t(`${NS}.${KIND_KEY[throttleKind(record)]}`, { code })
}

/* ---------- 等待：上游建议（是否采用）+ 实际冷却 ---------- */

function suggestionPart(t: Translate, n: number, applied: boolean, sameAsActual: boolean): string {
  if (!applied) return t(`${NS}.suggestedIgnored`, { n })
  return sameAsActual ? t(`${NS}.appliedUpstream`, { n }) : t(`${NS}.suggested`, { n })
}

function actualPart(t: Translate, n: number | null, hasSuggestion: boolean, isDefault: boolean): string {
  if (n === null) return isDefault && !hasSuggestion ? t(`${NS}.defaultUnknown`) : ''
  if (hasSuggestion) return t(`${NS}.actual`, { n })
  return t(`${NS}.${isDefault ? 'defaultFor' : 'cooldownFor'}`, { n })
}

export function cooldownWaitLabel(t: Translate, record: ModelCooldownRecord | null | undefined): string {
  const d = cooldownDecision(record)
  const suggested = d.suggestedSeconds
  const actual = d.effectiveSeconds
  const sameAsActual = suggested !== null && (actual === null || Math.abs(actual - suggested) <= SAME_SECONDS_TOLERANCE)
  const parts = [
    suggested === null ? '' : suggestionPart(t, suggested, d.applied, sameAsActual),
    d.applied && sameAsActual ? '' : actualPart(t, actual, suggested !== null, d.isDefault)
  ]
  return parts.filter(Boolean).join(' · ')
}

/** 完整一句：上游错误 · 等待 */
export function cooldownSummary(t: Translate, record: ModelCooldownRecord | null | undefined): string {
  return [throttleReasonLabel(t, record), cooldownWaitLabel(t, record)].filter(Boolean).join(' · ')
}
