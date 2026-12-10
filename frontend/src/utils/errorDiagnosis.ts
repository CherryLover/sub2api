// ============================================================================
//  错误请求诊断的纯函数层
//  ----------------------------------------------------------------------------
//  组件只渲染，这里负责三件事：
//    1. 统一归因   resolveAttribution   后端 attribution 优先，缺省按旧字段推断
//    2. 分组全貌   groupAccountRows     group_accounts 优先（部分快照不回退），缺省回退 candidates
//    3. 尝试经过   attemptErrorKind     error_kind 优先，缺省按状态码推断
//  所有输入字段都可能缺失（历史数据），函数一律容忍 null / undefined。
// ============================================================================
import type { OpsErrorLog } from '@/api/admin/ops'
import type {
  ErrorAttributionCategory,
  RoutingAccountChecks,
  RoutingAccountStage,
  RoutingAttempt,
  RoutingCandidate,
  RoutingDiagnosis,
  RoutingErrorKind,
  RoutingGate,
  RoutingGroupAccount
} from '@/types'
import { diagnosisAttempts, diagnosisCandidates } from './routingLabels'

type Translate = (key: string, params?: Record<string, unknown>) => string

const NS = 'admin.ops.errorDiagnosis'

// ---------------------------------------------------------------------------
//  1. 统一归因
// ---------------------------------------------------------------------------

export const ATTRIBUTION_CATEGORIES: ErrorAttributionCategory[] = [
  'upstream_rate_limit',
  'upstream_error',
  'gateway_no_account',
  'client_error',
  'internal'
]

/** 归因视觉：徽标底色 + 卡片左侧色条 */
export const ATTRIBUTION_STYLE: Record<ErrorAttributionCategory, { badge: string; accent: string }> = {
  upstream_rate_limit: {
    badge: 'bg-amber-100 text-amber-900 ring-amber-300 dark:bg-amber-900/40 dark:text-amber-200 dark:ring-amber-700',
    accent: 'bg-amber-500'
  },
  upstream_error: {
    badge: 'bg-red-100 text-red-900 ring-red-300 dark:bg-red-900/40 dark:text-red-200 dark:ring-red-700',
    accent: 'bg-red-600'
  },
  gateway_no_account: {
    badge: 'bg-teal-100 text-teal-900 ring-teal-300 dark:bg-teal-900/40 dark:text-teal-200 dark:ring-teal-700',
    accent: 'bg-teal-600'
  },
  client_error: {
    badge: 'bg-sky-100 text-sky-900 ring-sky-300 dark:bg-sky-900/40 dark:text-sky-200 dark:ring-sky-700',
    accent: 'bg-sky-500'
  },
  internal: {
    badge: 'bg-gray-200 text-gray-900 ring-gray-300 dark:bg-dark-700 dark:text-gray-100 dark:ring-dark-500',
    accent: 'bg-gray-500'
  }
}

/** 归因的输入：列表行 + 详情接口才有的上游字段（均可缺省） */
export type AttributionSource = Pick<
  OpsErrorLog,
  'phase' | 'error_owner' | 'status_code' | 'message' | 'error_reason' | 'routing_diagnosis' | 'attribution'
> & {
  upstream_status_code?: number | null
  upstream_error_message?: string
  upstream_error_detail?: string
  error_body?: string
}

export interface ResolvedAttribution {
  category: ErrorAttributionCategory
  rule: string
  clientStatus: number
  upstreamStatus: number | null
  summary: string
  raw: string
  /** true = 后端没下发 attribution，结果由前端推断 */
  derived: boolean
}

interface CategoryContext {
  phase: string
  owner: string
  status: number
  upstream: number
  reason: string
  noAccount: boolean
}

const RATE_LIMIT_REASON = /quota|rate_limit|concurrency|overload/

/** 状态码来自上游响应的阶段（与后端 upstreamReported 一致） */
const UPSTREAM_REPORT_PHASES = new Set(['upstream', 'account_auth'])

/** 上游透传状态码里真正归咎客户端的；401/402/403/404 是账号凭证、余额或上游配置问题 */
const UPSTREAM_CLIENT_FAULT_STATUSES = new Set([400, 413, 422])

/** 与后端 fromUpstream 一致的上游阶段 */
const UPSTREAM_PHASES = new Set(['upstream', 'network', 'account_auth'])

function upstreamReported(c: CategoryContext): boolean {
  return c.upstream > 0 && (UPSTREAM_REPORT_PHASES.has(c.phase) || c.owner === 'provider')
}

/** 与后端 clientFault 同构：上游报出的状态码只看白名单，否则看客户端 4xx（429 除外） */
function isClientFault(c: CategoryContext): boolean {
  if (upstreamReported(c)) return UPSTREAM_CLIENT_FAULT_STATUSES.has(c.upstream)
  return c.owner === 'client' || (c.status >= 400 && c.status < 500 && c.status !== 429)
}

/** 与后端同序的归类规则：第一条命中即为结果，兜底 internal */
const CATEGORY_RULES: Array<{ category: ErrorAttributionCategory; test: (c: CategoryContext) => boolean }> = [
  { category: 'client_error', test: isClientFault },
  { category: 'gateway_no_account', test: (c) => c.phase === 'routing' || c.noAccount },
  { category: 'upstream_rate_limit', test: (c) => c.status === 429 || c.upstream === 429 || RATE_LIMIT_REASON.test(c.reason) },
  { category: 'upstream_error', test: (c) => UPSTREAM_PHASES.has(c.phase) || c.upstream > 0 || c.status === 502 || c.status === 504 }
]

/** 与后端 opsClientStatusRules 一致；未列出的客户端错误为 invalid_request */
const CLIENT_STATUS_RULES: Record<number, string> = {
  401: 'unauthorized',
  402: 'payment_required',
  403: 'forbidden',
  404: 'not_found',
  413: 'request_too_large',
  429: 'client_rate_limit'
}

/** 与后端 opsUpstreamStatusRules 一致；未列出的按状态码类别归入 upstream_4xx / upstream_5xx */
const UPSTREAM_STATUS_RULES: Record<number, string> = {
  401: 'upstream_auth',
  402: 'upstream_payment_required',
  403: 'upstream_auth',
  404: 'upstream_not_found',
  429: 'upstream_429'
}

const NO_ACCOUNT_MESSAGE = /no available (\w+ )?accounts?/i

function lastFailedAttemptStatus(diag: RoutingDiagnosis | null | undefined): number | null {
  const failed = diagnosisAttempts(diag).filter((a) => a.status_code > 0)
  return failed.length > 0 ? failed[failed.length - 1].status_code : null
}

function isCategory(value: unknown): value is ErrorAttributionCategory {
  return ATTRIBUTION_CATEGORIES.includes(value as ErrorAttributionCategory)
}

function categoryContext(log: AttributionSource, upstream: number | null): CategoryContext {
  return {
    phase: String(log.phase || '').toLowerCase(),
    owner: String(log.error_owner || '').toLowerCase(),
    status: log.status_code || 0,
    upstream: upstream || 0,
    reason: String(log.routing_diagnosis?.reason || log.error_reason || '').trim(),
    noAccount: NO_ACCOUNT_MESSAGE.test(log.message || '')
  }
}

function deriveCategory(ctx: CategoryContext): ErrorAttributionCategory {
  return CATEGORY_RULES.find((r) => r.test(ctx))?.category ?? 'internal'
}

/** 规则码与后端同形：调度原因 → 客户端错误码 → 上游状态码 → http_状态码 */
function deriveRule(ctx: CategoryContext): string {
  if (ctx.reason) return ctx.reason
  if (isClientFault(ctx)) {
    const status = upstreamReported(ctx) ? ctx.upstream : ctx.status
    return CLIENT_STATUS_RULES[status] ?? 'invalid_request'
  }
  if (!ctx.upstream) return `http_${ctx.status}`
  return UPSTREAM_STATUS_RULES[ctx.upstream] ?? `upstream_${Math.floor(ctx.upstream / 100)}xx`
}

/** 统一归因：后端字段逐项优先，缺哪项补哪项 */
export function resolveAttribution(log: AttributionSource): ResolvedAttribution {
  const a = log.attribution
  const category = a?.category
  const upstreamStatus = a?.upstream_status ?? log.upstream_status_code ?? lastFailedAttemptStatus(log.routing_diagnosis)
  const ctx = categoryContext(log, upstreamStatus)
  return {
    category: isCategory(category) ? category : deriveCategory(ctx),
    rule: a?.rule || deriveRule(ctx),
    clientStatus: a?.client_status || log.status_code || 0,
    upstreamStatus: upstreamStatus || null,
    summary: a?.summary || extractErrorMessage(log.upstream_error_message || log.message),
    raw: a?.raw_response || log.upstream_error_detail || log.error_body || log.routing_diagnosis?.raw || log.message || '',
    derived: !a
  }
}

const SUMMARY_MAX = 200

/** 从 JSON 错误体 / 长文本里抽出一句话 */
export function extractErrorMessage(msg: string | null | undefined): string {
  const text = String(msg || '').trim()
  if (!text) return ''
  try {
    const obj = JSON.parse(text)
    const picked = obj?.error?.message ?? obj?.message ?? obj?.detail
    if (picked) return String(picked)
  } catch {
    // 不是 JSON，按纯文本处理
  }
  return text.length > SUMMARY_MAX ? `${text.slice(0, SUMMARY_MAX)}…` : text
}

/** 原始响应：能解析成 JSON 就缩进展示，否则原样 */
export function prettyRaw(raw: string | null | undefined): string {
  const text = String(raw || '')
  try {
    return JSON.stringify(JSON.parse(text), null, 2)
  } catch {
    return text
  }
}

/**
 * 归因专属规则码（与后端 ops_error_attribution.go 规则表一一对应）。
 * 选号失败时后端直接把调度原因码当作 rule（如 model_not_supported），那些交给路由原因翻译。
 */
export const ATTRIBUTION_RULES = [
  // client_error
  'invalid_request',
  'unauthorized',
  'payment_required',
  'forbidden',
  'not_found',
  'request_too_large',
  'client_rate_limit',
  // gateway_no_account
  'no_available_account',
  'quota_auto_pause_5h',
  'quota_auto_pause_7d',
  // upstream_rate_limit
  'upstream_429',
  'upstream_overloaded',
  'upstream_quota',
  'concurrency_full',
  // upstream_error
  'upstream_timeout',
  'upstream_network',
  'upstream_auth',
  'upstream_payment_required',
  'upstream_not_found',
  'upstream_4xx',
  'upstream_5xx',
  'upstream_error',
  // internal
  'internal_error'
] as const

const KNOWN_RULES = new Set<string>(ATTRIBUTION_RULES)

/** 规则码文案：归因专属规则走 errorDiagnosis.rules，其余交给路由原因翻译 */
export function attributionRuleLabel(t: Translate, rule: string, reasonLabel: (code: string) => string): string {
  return KNOWN_RULES.has(rule) ? t(`${NS}.rules.${rule}`) : reasonLabel(rule)
}

/**
 * 后端 summary 是中文句子「标签（规则码）：上游或原始错误」。
 * 去掉「标签（规则码）」头，只留冒号后的错误正文；不符合该格式时原样返回。
 */
const SUMMARY_HEAD = /^[^：（]+（[a-z0-9_]+）(?:：|$)/

export function summaryBody(summary: string | null | undefined): string {
  const text = String(summary || '')
  return text.replace(SUMMARY_HEAD, '').trim()
}

/** 摘要按界面语言展示：中文直接用后端句子；其他语言标题由 category + rule 本地化，这里只给错误正文 */
export function localizedSummary(summary: string | null | undefined, locale: string): string {
  return locale.toLowerCase().startsWith('zh') ? String(summary || '') : summaryBody(summary)
}

// ---------------------------------------------------------------------------
//  2. 分组全貌
// ---------------------------------------------------------------------------

export const ACCOUNT_STAGES: RoutingAccountStage[] = ['chosen', 'tried', 'eligible', 'rejected', 'not_in_pool']

export const STAGE_CLASS: Record<RoutingAccountStage, string> = {
  chosen: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-200',
  tried: 'bg-red-100 text-red-800 dark:bg-red-900/40 dark:text-red-200',
  eligible: 'bg-sky-100 text-sky-800 dark:bg-sky-900/40 dark:text-sky-200',
  rejected: 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-200',
  not_in_pool: 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
}

const PROBLEM_STAGES = new Set<string>(['tried', 'rejected', 'not_in_pool'])

/** 合格但按负载/优先级没轮到：与后端 stageOf 一致，仍算可承接 */
const NOT_SELECTED = 'not_selected'

/** 账号本身正常，只是本次选号没评估到 / 没轮到：不算问题账号 */
const BENIGN_REASONS = new Set<string>(['not_evaluated', NOT_SELECTED])

/** 账号多于这个数时默认只看问题账号 */
export const ACCOUNTS_COLLAPSE_THRESHOLD = 8

export interface GroupAccountRow {
  id: number
  name: string
  platform: string
  stage: RoutingAccountStage | string
  reason: string
  reasonDetail: string
  recoverAt: string | null
  loadCurrent: number
  loadMax: number
  attempts: number[]
  // ---- 模型级冷却（MSC）新增：历史记录缺省为 null / 空 ----
  status: string
  schedulable: boolean | null
  /** 后端选号当刻的逐项检查（group_accounts[].checks） */
  checks: RoutingAccountChecks | null
  /** 旧候选池的关卡结果（candidates[].checks），checks 缺省时用来推断 */
  gates: Partial<Record<RoutingGate, boolean>>
  quota5hPct: number | null
  quota7dPct: number | null
  loadWaiting: number | null
  cooldownUntil: string | null
  cooldownReason: string
}

function attemptNumbersByAccount(diag: RoutingDiagnosis | null | undefined): Map<number, number[]> {
  const map = new Map<number, number[]>()
  for (const a of diagnosisAttempts(diag)) {
    map.set(a.account_id, [...(map.get(a.account_id) ?? []), a.attempt])
  }
  return map
}

function candidateStage(c: RoutingCandidate, tried: boolean): RoutingAccountStage {
  if (c.chosen) return 'chosen'
  if (tried) return 'tried'
  return !c.reason || c.reason === NOT_SELECTED ? 'eligible' : 'rejected'
}

function fromGroupAccount(a: RoutingGroupAccount, attempts: Map<number, number[]>): GroupAccountRow {
  const own = a.attempts ?? []
  return {
    id: a.account_id,
    name: a.account_name || `#${a.account_id}`,
    platform: a.platform || '',
    stage: a.stage || 'rejected',
    reason: a.reason || '',
    reasonDetail: a.reason_detail || '',
    recoverAt: a.recover_at || null,
    loadCurrent: a.load_current ?? 0,
    loadMax: a.load_max ?? 0,
    attempts: own.length > 0 ? own : attempts.get(a.account_id) ?? [],
    status: a.status || '',
    schedulable: a.schedulable ?? null,
    checks: a.checks ?? null,
    gates: {},
    quota5hPct: a.quota_5h_used_pct ?? null,
    quota7dPct: a.quota_7d_used_pct ?? null,
    loadWaiting: a.load_waiting ?? null,
    cooldownUntil: a.cooldown_until || null,
    cooldownReason: a.cooldown_reason || ''
  }
}

function fromCandidate(c: RoutingCandidate, attempts: Map<number, number[]>): GroupAccountRow {
  const tried = attempts.get(c.account_id) ?? []
  return {
    id: c.account_id,
    name: c.account_name || `#${c.account_id}`,
    platform: c.platform || '',
    stage: candidateStage(c, tried.length > 0),
    reason: c.reason || '',
    reasonDetail: '',
    recoverAt: c.recover_at || null,
    loadCurrent: c.load_current ?? 0,
    loadMax: c.load_max ?? 0,
    attempts: tried,
    status: '',
    schedulable: null,
    checks: null,
    gates: c.checks ?? {},
    quota5hPct: null,
    quota7dPct: null,
    loadWaiting: null,
    cooldownUntil: null,
    cooldownReason: ''
  }
}

export function hasGroupAccounts(diag: RoutingDiagnosis | null | undefined): boolean {
  return Array.isArray(diag?.group_accounts) && diag!.group_accounts!.length > 0
}

/** 部分快照：健康账号已省略，明细为空也不能回退 candidates（那会把省略误显示成全貌） */
export function isPartialSnapshot(diag: RoutingDiagnosis | null | undefined): boolean {
  return diag?.group_accounts_partial === true
}

function stageRank(stage: string): number {
  const i = ACCOUNT_STAGES.indexOf(stage as RoutingAccountStage)
  return i < 0 ? ACCOUNT_STAGES.length : i
}

/** 账号明细：按 stage 排序（承接 → 尝试 → 可承接 → 被拒 → 未进池），同 stage 保持原序 */
export function groupAccountRows(diag: RoutingDiagnosis | null | undefined): GroupAccountRow[] {
  const attempts = attemptNumbersByAccount(diag)
  const rows = hasGroupAccounts(diag) || isPartialSnapshot(diag)
    ? (diag!.group_accounts ?? []).map((a) => fromGroupAccount(a, attempts))
    : diagnosisCandidates(diag).map((c) => fromCandidate(c, attempts))
  return rows.sort((a, b) => stageRank(a.stage) - stageRank(b.stage))
}

export function isProblemRow(row: GroupAccountRow): boolean {
  return PROBLEM_STAGES.has(row.stage) && !BENIGN_REASONS.has(row.reason)
}

export interface FunnelCounts {
  total: number
  inPool: number
  eligible: number
  tried: number
}

/** 漏斗：后端 summary 优先，缺省由账号明细推算 */
export function diagnosisSummary(diag: RoutingDiagnosis | null | undefined, rows: GroupAccountRow[]): FunnelCounts {
  const s = diag?.summary
  if (s) return { total: s.total, inPool: s.in_pool, eligible: s.eligible, tried: s.tried }
  const count = (stages: string[]) => rows.filter((r) => stages.includes(r.stage)).length
  const total = rows.length || diag?.pool_size || 0
  return {
    total,
    inPool: total - count(['not_in_pool']),
    eligible: count(['eligible', 'tried', 'chosen']),
    tried: count(['tried', 'chosen'])
  }
}

/** 网关排队总数：后端 summary.waiting 优先，缺省累加明细；都没有（旧数据）为 null */
export function gatewayWaiting(diag: RoutingDiagnosis | null | undefined, rows: GroupAccountRow[]): number | null {
  if (typeof diag?.summary?.waiting === 'number') return diag.summary.waiting
  const known = rows.filter((r) => r.loadWaiting !== null)
  return known.length > 0 ? known.reduce((sum, r) => sum + (r.loadWaiting ?? 0), 0) : null
}

const MINUTE_MS = 60_000

/** 预计恢复：相对现在的时间（已过 / N 分钟后 / 约 N 小时后 / 约 N 天后） */
export function formatRecoverRelative(t: Translate, iso: string | null | undefined, now = Date.now()): string {
  const at = iso ? Date.parse(iso) : NaN
  if (!Number.isFinite(at)) return ''
  const minutes = Math.ceil((at - now) / MINUTE_MS)
  if (minutes <= 0) return t(`${NS}.recover.passed`)
  if (minutes < 60) return t(`${NS}.recover.inMinutes`, { n: minutes })
  if (minutes < 24 * 60) return t(`${NS}.recover.inHours`, { n: Math.round(minutes / 60) })
  return t(`${NS}.recover.inDays`, { n: Math.round(minutes / (24 * 60)) })
}

// ---------------------------------------------------------------------------
//  3. 尝试经过
// ---------------------------------------------------------------------------

/** 失败类型：后端 error_kind 优先，缺省按状态码推断；成功的尝试为空 */
export function attemptErrorKind(a: RoutingAttempt): RoutingErrorKind | string {
  if (a.error_kind) return a.error_kind
  if (a.status_code >= 200 && a.status_code < 300) return ''
  if (a.status_code === 0) return 'network'
  return a.status_code === 429 ? 'rate_limit' : 'upstream_error'
}
