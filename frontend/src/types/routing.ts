// ============================================================================
//  调度可视化类型（选号诊断 / 选号信息）
//  ----------------------------------------------------------------------------
//  字段名与后端 routing_observer.go / routing_group_snapshot.go 的 json tag 一一对应。
//  模型级冷却（MSC）新增字段一律可选：历史记录没有它们，组件必须能降级展示。
// ============================================================================


/** 账号检查关卡名：平台 / 状态 / 额度 / 模型 / 空位 */
export type RoutingGate = 'platform' | 'schedulable' | 'quota' | 'model' | 'capacity'

/** 上游失败后接下来怎么办 */
export type RoutingNext = 'same_account' | 'switch' | 'give_up'

/** 成功请求的选号方式 */
export type RoutingMethod = 'load_balance' | 'sticky' | 'single'

/** 用量明细「选号方式」筛选值（后端 routing_method 查询参数） */
export type RoutingMethodFilter = 'load_balance' | 'sticky' | 'switched' | 'queued'

export interface RoutingCandidate {
  account_id: number
  account_name: string
  platform?: string
  /** 关卡 -> 是否通过；未检查到的关卡不出现 */
  checks?: Partial<Record<RoutingGate, boolean>> & Record<string, boolean>
  /** 没选它的原因代码；选中的账号为空 */
  reason?: string
  recover_at?: string | null
  load_current: number
  load_max: number
  chosen?: boolean
}

export interface RoutingAttempt {
  attempt: number
  account_id: number
  account_name: string
  /** 0 表示网络错误 / 没有响应 */
  status_code: number
  duration_ms: number
  next?: RoutingNext | string
  /** 失败类型；旧数据为空时前端按状态码推断 */
  error_kind?: RoutingErrorKind | string
  /** 上游错误消息（截断 ≤512） */
  upstream_message?: string
  /** 上游建议的等待秒数（可能只记录、未采用）；未给出时缺省 */
  retry_after_seconds?: number | null
  /** 上游建议是否被采用为冷却时长；旧数据缺省 */
  retry_after_applied?: boolean
  /** 实际生效的冷却秒数；旧数据缺省 */
  cooldown_seconds?: number | null
  /** 等待时间来源：header:retry-after / body:resets_in_seconds / default … */
  retry_after_source?: string
  /** 本次失败写入冷却的模型 scope */
  cooldown_model?: string
  cooldown_until?: string | null
  /** 上游完整响应头（小写 key，敏感值已脱敏为 [redacted]） */
  upstream_headers?: Record<string, string> | null
}

/** 上游一次尝试的失败类型 */
export type RoutingErrorKind = 'rate_limit' | 'upstream_error' | 'network' | 'timeout'

/**
 * 分组成员在本次选号里走到了哪一步：
 * not_in_pool 未进候选池 → rejected 进池被拒 → eligible 可承接未尝试 → tried 尝试失败 → chosen 最终承接
 */
export type RoutingAccountStage = 'not_in_pool' | 'rejected' | 'eligible' | 'tried' | 'chosen'

/** 分组全量账号快照中的一行（routing_diagnosis.group_accounts[]） */
export interface RoutingGroupAccount {
  account_id: number
  account_name?: string
  platform?: string
  status?: string
  schedulable?: boolean
  stage: RoutingAccountStage | string
  /** 不可承接原因码，与 candidates[].reason 共用一套 */
  reason?: string
  reason_detail?: string
  recover_at?: string | null
  load_current?: number
  load_max?: number
  /** 关联的 attempts[].attempt 序号 */
  attempts?: number[] | null
  /** 选号当刻的逐项检查；旧数据缺省时前端按 stage / reason 推断 */
  checks?: RoutingAccountChecks | null
  quota_5h_used_pct?: number | null
  quota_7d_used_pct?: number | null
  /** 网关本地排队数 */
  load_waiting?: number
  /** 本次请求模型的冷却截止时间与原因（upstream_429 / upstream_502_overloaded …） */
  cooldown_until?: string | null
  cooldown_reason?: string
  captured_at?: string
}

/** 分组账号在选号当刻的逐项检查结果 */
export interface RoutingAccountChecks {
  status_ok: boolean
  /** 账号配置了额度窗口 / 自动暂停阈值 */
  quota_limited: boolean
  /** 没超过任何额度阈值 */
  quota_ok: boolean
  model_supported: boolean
  /** true = 该模型正在冷却 */
  model_cooldown: boolean
  /** load_current < load_max */
  has_slot: boolean
}

/** 选号漏斗计数 */
export interface RoutingDiagnosisSummary {
  total: number
  in_pool: number
  eligible: number
  tried: number
  /** 网关排队总数（group_accounts[].load_waiting 之和） */
  waiting?: number
}

/** 失败请求的选号诊断（ops_error_logs.routing_diagnosis） */
export interface RoutingDiagnosis {
  group_id?: number
  group_name?: string
  model?: string
  pool_size: number
  candidates: RoutingCandidate[] | null
  attempts?: RoutingAttempt[] | null
  reason?: string
  raw?: string
  /** 漏斗计数；旧数据缺省时由 group_accounts / candidates 推算 */
  summary?: RoutingDiagnosisSummary | null
  /** 分组全量账号快照；旧数据缺省时回退到 candidates */
  group_accounts?: RoutingGroupAccount[] | null
  /**
   * 仅详情接口：true = 部分快照（同一分组 30 秒内只存一份完整快照），
   * group_accounts 只含未承接请求的账号（tried / rejected / not_in_pool），summary 仍为全量
   */
  group_accounts_partial?: boolean
}

/** 错误归因大类（后端纯函数计算，旧数据由前端按原字段推断） */
export type ErrorAttributionCategory =
  | 'upstream_rate_limit'
  | 'upstream_error'
  | 'gateway_no_account'
  | 'client_error'
  | 'internal'

/** 错误请求的统一归因（ops_error_logs 列表 / 详情接口的 attribution 字段） */
export interface ErrorAttribution {
  category: ErrorAttributionCategory | string
  /** 命中的规则码：upstream_429 / quota_auto_pause_5h / no_available_account … */
  rule?: string
  client_status?: number
  upstream_status?: number | null
  /** 标准化一句话摘要 */
  summary?: string
  /** 上游错误体或原始错误信息（截断 ≤8KB） */
  raw_response?: string
}

/** 成功请求的选号信息（usage_logs.routing_info） */
export interface RoutingInfo {
  method: RoutingMethod | string
  candidate_count: number
  candidates?: RoutingCandidate[] | null
  queue_wait_ms?: number
  attempts?: RoutingAttempt[] | null
}
