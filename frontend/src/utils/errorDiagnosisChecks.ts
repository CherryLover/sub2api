// ============================================================================
//  错误诊断 · 两张表的纯函数层（分组账号检查 / 尝试路径）
//  ----------------------------------------------------------------------------
//    1. 逐项检查   accountVerdicts     后端 checks 优先；旧记录按 stage / reason / 关卡推断
//    2. 模型冷却   accountCooldown     账号快照优先；缺省回退到该账号最后一次尝试
//    3. 文案       冷却原因 / 等待来源 / 倒计时 / 响应头
//  每一项检查是三值：true ✓ / false ✗ / null —（旧记录没有这项信息）。
// ============================================================================
import type { RoutingAttempt, RoutingGate } from '@/types'
import type { GroupAccountRow } from './errorDiagnosis'

type Translate = (key: string, params?: Record<string, unknown>) => string

const NS = 'admin.ops.errorDiagnosis'

// ---------------------------------------------------------------------------
//  1. 逐项检查
// ---------------------------------------------------------------------------

export interface AccountVerdicts {
  statusOk: boolean | null
  /** 是否配置了额度限制：事实陈述，不分好坏 */
  quotaLimited: boolean | null
  quotaOk: boolean | null
  modelSupported: boolean | null
  /** true = 该模型正在冷却 */
  cooling: boolean | null
  hasSlot: boolean | null
}

type Verdicts = Partial<AccountVerdicts>

const UNKNOWN: AccountVerdicts = {
  statusOk: null,
  quotaLimited: null,
  quotaOk: null,
  modelSupported: null,
  cooling: null,
  hasSlot: null
}

/** 走到 eligible 及以后 = 所有关卡都过了 */
const PASSED_ALL_GATES: Verdicts = { statusOk: true, quotaOk: true, modelSupported: true, cooling: false }
const PASSED_STAGES = new Set<string>(['eligible', 'tried', 'chosen'])

/** 旧候选池关卡 → 检查项 */
const GATE_VERDICT: Array<[RoutingGate, keyof AccountVerdicts]> = [
  ['schedulable', 'statusOk'],
  ['quota', 'quotaOk'],
  ['model', 'modelSupported'],
  ['capacity', 'hasSlot']
]

/** 拒绝原因 → 它说明了哪一项没过 */
const STATUS_FAIL: Verdicts = { statusOk: false }
const COOLING: Verdicts = { cooling: true }
const REASON_VERDICT: Record<string, Verdicts> = {
  account_status_error: STATUS_FAIL,
  account_disabled: STATUS_FAIL,
  not_schedulable: STATUS_FAIL,
  temp_unschedulable: STATUS_FAIL,
  model_not_supported: { modelSupported: false },
  concurrency_full: { hasSlot: false },
  capacity_full: { hasSlot: false },
  model_rate_limited: COOLING,
  rate_limited: COOLING,
  overloaded: COOLING
}

function reasonVerdict(reason: string): Verdicts {
  if (reason.startsWith('quota_auto_pause')) return { quotaLimited: true, quotaOk: false }
  return REASON_VERDICT[reason] ?? {}
}

function gateVerdict(gates: GroupAccountRow['gates']): Verdicts {
  const out: Verdicts = {}
  for (const [gate, key] of GATE_VERDICT) {
    const passed = gates[gate]
    if (typeof passed === 'boolean') out[key] = passed
  }
  return out
}

function loadVerdict(row: GroupAccountRow): Verdicts {
  return row.loadMax > 0 ? { hasSlot: row.loadCurrent < row.loadMax } : {}
}

/** 旧记录：低优先级的证据先铺底，越具体的证据越往后覆盖 */
function inferVerdicts(row: GroupAccountRow, now: number): AccountVerdicts {
  return {
    ...UNKNOWN,
    ...(PASSED_STAGES.has(row.stage) ? PASSED_ALL_GATES : {}),
    ...loadVerdict(row),
    ...gateVerdict(row.gates),
    ...(isFuture(row.cooldownUntil, now) ? COOLING : {}),
    ...reasonVerdict(row.reason)
  }
}

export function accountVerdicts(row: GroupAccountRow, now = Date.now()): AccountVerdicts {
  const c = row.checks
  if (!c) return inferVerdicts(row, now)
  return {
    statusOk: c.status_ok,
    quotaLimited: c.quota_limited,
    quotaOk: c.quota_ok,
    modelSupported: c.model_supported,
    cooling: c.model_cooldown,
    hasSlot: c.has_slot
  }
}

// ---------------------------------------------------------------------------
//  2. 模型冷却
// ---------------------------------------------------------------------------

export interface CooldownView {
  until: string | null
  reason: string
  /** 等待时间来源（只有尝试记录里有） */
  source: string
  retryAfterSeconds: number | null
}

function isFuture(iso: string | null | undefined, now: number): boolean {
  const at = iso ? Date.parse(iso) : NaN
  return Number.isFinite(at) && at > now
}

function lastCooldownAttempt(accountId: number, attempts: RoutingAttempt[]): RoutingAttempt | undefined {
  return [...attempts].reverse().find((a) => a.account_id === accountId && (a.cooldown_until || a.retry_after_source))
}

/** 冷却信息：账号快照优先，缺省回退到该账号最后一次写了冷却的尝试 */
export function accountCooldown(row: GroupAccountRow, attempts: RoutingAttempt[]): CooldownView {
  const a = lastCooldownAttempt(row.id, attempts)
  return {
    until: row.cooldownUntil || a?.cooldown_until || null,
    reason: row.cooldownReason,
    source: a?.retry_after_source || '',
    retryAfterSeconds: a?.retry_after_seconds ?? null
  }
}

// ---------------------------------------------------------------------------
//  3. 文案
// ---------------------------------------------------------------------------

const COOLDOWN_REASON = /^upstream_(\d{3})(_overloaded)?/

/** upstream_429 → 上游 429；upstream_502_overloaded → 上游 502 过载；其它原样 */
export function cooldownReasonLabel(t: Translate, reason: string | null | undefined): string {
  const m = COOLDOWN_REASON.exec(String(reason || ''))
  if (!m) return String(reason || '')
  return t(`${NS}.cooldown.${m[2] ? 'overloaded' : 'status'}`, { code: m[1] })
}

const WAIT_SOURCE = /^(header|body):(.+)$/

/** header:retry-after → 响应头 retry-after；default → 未给出等待时间 */
export function waitSourceLabel(t: Translate, source: string | null | undefined): string {
  const raw = String(source || '')
  if (raw === 'default') return t(`${NS}.waitSource.default`)
  const m = WAIT_SOURCE.exec(raw)
  return m ? t(`${NS}.waitSource.${m[1]}`, { name: m[2] }) : raw
}

/** 剩余毫秒；时间无效返回 null，已过返回 ≤0 */
export function remainingMs(iso: string | null | undefined, now: number): number | null {
  const at = iso ? Date.parse(iso) : NaN
  return Number.isFinite(at) ? at - now : null
}

const pad = (n: number) => String(n).padStart(2, '0')

/** 秒级倒计时：1h 02m / 4m 05s / 12s */
export function formatCountdown(ms: number): string {
  const total = Math.max(0, Math.ceil(ms / 1000))
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  if (h > 0) return `${h}h ${pad(m)}m`
  return m > 0 ? `${m}m ${pad(s)}s` : `${s}s`
}

export function formatPct(pct: number | null | undefined): string {
  return typeof pct === 'number' && Number.isFinite(pct) ? `${Math.round(pct)}%` : ''
}

/** 响应头按 key 排序，便于对照 */
export function headerEntries(headers: Record<string, string> | null | undefined): Array<[string, string]> {
  return Object.entries(headers ?? {}).sort(([a], [b]) => a.localeCompare(b))
}

/** 复制用的纯文本：一行一个 `key: value` */
export function headersText(headers: Record<string, string> | null | undefined): string {
  return headerEntries(headers).map(([k, v]) => `${k}: ${v}`).join('\n')
}
