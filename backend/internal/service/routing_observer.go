package service

import (
	"sync"
	"time"
)

// 调度可视化的共享契约：选号诊断（失败请求）、选号信息（成功请求）和
// 实时路由事件。错误请求 / 用量明细 / 调度拓扑三处都只依赖这里的结构，
// 字段名即 JSON 字段名，前端按同名读取。

// Routing event types published to RoutingObservers.
const (
	RoutingEventRequestStart  = "request_start"  // 请求进入调度
	RoutingEventBlocked       = "blocked"        // 关卡拦下，没有可用账号（Reason 为拦下原因）
	RoutingEventAttempt       = "attempt"        // 发往某个上游账号（Attempt 从 1 开始）
	RoutingEventAttemptFailed = "attempt_failed" // 上游报错（Next 说明接下来怎么办）
	RoutingEventRequestDone   = "request_done"   // 请求结束（StatusCode 为返回给客户端的状态码）
)

// Values of RoutingEvent.Next / RoutingAttempt.Next after an upstream failure.
const (
	RoutingNextSameAccount = "same_account" // 原账号等一会儿再试
	RoutingNextSwitch      = "switch"       // 排除这个账号，换下一个
	RoutingNextGiveUp      = "give_up"      // 不再重试，错误返回给客户端
)

// Values of RoutingInfo.Method.
const (
	RoutingMethodLoadBalance = "load_balance" // 按负载在多个候选里挑
	RoutingMethodSticky      = "sticky"       // 沿用同一会话上次的账号
	RoutingMethodSingle      = "single"       // 只有一个候选
)

// RoutingEvent is one step of a request's routing lifecycle.
type RoutingEvent struct {
	Type          string     `json:"type"`
	RequestID     string     `json:"request_id"`
	APIKeyID      int64      `json:"api_key_id,omitempty"`
	GroupID       int64      `json:"group_id,omitempty"`
	AccountID     int64      `json:"account_id,omitempty"`
	Attempt       int        `json:"attempt,omitempty"`
	StatusCode    int        `json:"status_code,omitempty"`
	Next          string     `json:"next,omitempty"`
	Reason        string     `json:"reason,omitempty"`
	CooldownUntil *time.Time `json:"cooldown_until,omitempty"`
	At            time.Time  `json:"at"`
}

// RoutingObserver receives routing events. Implementations must be fast and
// non-blocking: OnRoutingEvent runs on the request path.
type RoutingObserver interface {
	OnRoutingEvent(RoutingEvent)
}

var (
	routingObserversMu sync.RWMutex
	routingObservers   []RoutingObserver
)

// RegisterRoutingObserver adds an observer; it returns a function that removes it.
func RegisterRoutingObserver(o RoutingObserver) (unregister func()) {
	if o == nil {
		return func() {}
	}
	routingObserversMu.Lock()
	routingObservers = append(routingObservers, o)
	routingObserversMu.Unlock()
	return func() {
		routingObserversMu.Lock()
		defer routingObserversMu.Unlock()
		for i, cur := range routingObservers {
			if cur == o {
				routingObservers = append(routingObservers[:i:i], routingObservers[i+1:]...)
				return
			}
		}
	}
}

// EmitRoutingEvent delivers ev to every registered observer. A panicking
// observer never breaks the request path.
func EmitRoutingEvent(ev RoutingEvent) {
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	routingObserversMu.RLock()
	observers := routingObservers
	routingObserversMu.RUnlock()
	for _, o := range observers {
		func() {
			defer func() { _ = recover() }()
			o.OnRoutingEvent(ev)
		}()
	}
}

// RoutingCandidate is one account the scheduler looked at.
type RoutingCandidate struct {
	AccountID   int64  `json:"account_id"`
	AccountName string `json:"account_name"`
	Platform    string `json:"platform,omitempty"`
	// Checks: gate name -> passed. A gate that was never evaluated (an earlier
	// gate already excluded the account) is absent. Gate names:
	// platform, schedulable, quota, model, capacity.
	Checks map[string]bool `json:"checks,omitempty"`
	// Reason is the machine code of why the account was not chosen; empty for
	// the chosen account. Uses the same codes as the scheduler filter stats
	// (model_not_supported, not_schedulable, model_rate_limited, excluded, ...).
	Reason      string     `json:"reason,omitempty"`
	RecoverAt   *time.Time `json:"recover_at,omitempty"`
	LoadCurrent int        `json:"load_current"`
	LoadMax     int        `json:"load_max"`
	Chosen      bool       `json:"chosen,omitempty"`
}

// RoutingAttempt is one upstream attempt during failover.
type RoutingAttempt struct {
	Attempt     int    `json:"attempt"`
	AccountID   int64  `json:"account_id"`
	AccountName string `json:"account_name"`
	StatusCode  int    `json:"status_code"` // 0 = network error / no response
	DurationMs  int64  `json:"duration_ms"`
	Next        string `json:"next,omitempty"` // same_account | switch | give_up; empty when it succeeded
	// ErrorKind classifies a failed attempt: rate_limit | upstream_error |
	// network | timeout. Empty for successful attempts.
	ErrorKind string `json:"error_kind,omitempty"`
	// UpstreamMessage is the upstream error text, truncated to
	// RoutingAttemptMessageMaxLen bytes.
	UpstreamMessage string `json:"upstream_message,omitempty"`
	// RetryAfterSeconds / RetryAfterSource: the upstream-SUGGESTED wait parsed
	// from the failed response (nil when upstream gave none). Recorded even
	// when not applied (overloaded → default cooldown).
	RetryAfterSeconds *int   `json:"retry_after_seconds,omitempty"`
	RetryAfterSource  string `json:"retry_after_source,omitempty"`
	// RetryAfterApplied: true when the cooldown used the upstream wait (429),
	// false when the default cooldown was applied; nil when unknown.
	RetryAfterApplied *bool `json:"retry_after_applied,omitempty"`
	// CooldownModel / CooldownUntil / CooldownSeconds: the (account, model)
	// cooldown in effect after this failure and its length.
	CooldownModel   string     `json:"cooldown_model,omitempty"`
	CooldownUntil   *time.Time `json:"cooldown_until,omitempty"`
	CooldownSeconds int        `json:"cooldown_seconds,omitempty"`
	// UpstreamHeaders is the full redacted upstream response header set
	// (lower-cased keys, see CaptureUpstreamHeaders). Diagnosis only.
	UpstreamHeaders map[string]string `json:"upstream_headers,omitempty"`
}

// RoutingDiagnosis explains a request that ended without a usable account
// (stored on ops_error_logs.routing_diagnosis).
type RoutingDiagnosis struct {
	GroupID    int64              `json:"group_id,omitempty"`
	GroupName  string             `json:"group_name,omitempty"`
	Model      string             `json:"model,omitempty"`
	PoolSize   int                `json:"pool_size"`
	Candidates []RoutingCandidate `json:"candidates"`
	Attempts   []RoutingAttempt   `json:"attempts,omitempty"`
	Reason     string             `json:"reason,omitempty"` // dominant reason code, same as ops_error_logs.error_reason
	Raw        string             `json:"raw,omitempty"`    // original scheduler error text

	// Summary / GroupAccounts snapshot every member of the group, including
	// accounts that never entered the candidate pool. Filled asynchronously by
	// the ops error writer (see routing_group_snapshot.go); nil on old rows.
	Summary       *RoutingGroupSummary  `json:"summary,omitempty"`
	GroupAccounts []RoutingGroupAccount `json:"group_accounts,omitempty"`
	// GroupAccountsPartial: 同一分组短时间内已存过完整快照，本条 group_accounts
	// 只保留没能承接请求的账号（tried / rejected / not_in_pool），summary 仍是全量。
	GroupAccountsPartial bool `json:"group_accounts_partial,omitempty"`

	// traced holds every candidate the trace recorded (Candidates is capped
	// for storage); the group snapshot reads it. Never persisted.
	traced []RoutingCandidate
	// recorded holds every attempt the trace recorded (Attempts is only its
	// last RoutingDiagnosisMaxAttempts for storage); tried counts and the
	// group snapshot read it. Never persisted.
	recorded []RoutingAttempt
	// selection marks the last selection call (time + matched platform); the
	// group snapshot evaluates member state as of it. Never persisted.
	selection routingSelectionMark
}

// allCandidates returns every traced candidate; Candidates when the
// diagnosis was not built by a trace (decoded rows, tests).
func (d *RoutingDiagnosis) allCandidates() []RoutingCandidate {
	if d.traced != nil {
		return d.traced
	}
	return d.Candidates
}

// allAttempts returns every recorded attempt; Attempts when the diagnosis
// was not built by a trace (decoded rows, tests).
func (d *RoutingDiagnosis) allAttempts() []RoutingAttempt {
	if d.recorded != nil {
		return d.recorded
	}
	return d.Attempts
}

// EstimatedBytes approximates the in-memory / JSON size of d for ops queue
// byte accounting without marshalling it. Counts every traced candidate and
// recorded attempt: Candidates / Attempts are capped views of the same
// backing arrays.
func (d *RoutingDiagnosis) EstimatedBytes() int {
	if d == nil {
		return 0
	}
	size := 128 + len(d.GroupName) + len(d.Model) + len(d.Reason) + len(d.Raw)
	for _, c := range d.allCandidates() {
		size += 192 + len(c.AccountName) + len(c.Reason)
	}
	for _, a := range d.allAttempts() {
		size += 128 + len(a.AccountName) + len(a.UpstreamMessage) + len(a.CooldownModel)
		for k, v := range a.UpstreamHeaders {
			size += 8 + len(k) + len(v)
		}
	}
	return size
}

// RoutingInfo explains how a successful request picked its account
// (stored on usage_logs.routing_info).
type RoutingInfo struct {
	Method         string             `json:"method"` // load_balance | sticky | single
	CandidateCount int                `json:"candidate_count"`
	Candidates     []RoutingCandidate `json:"candidates,omitempty"`
	QueueWaitMs    int64              `json:"queue_wait_ms,omitempty"`
	Attempts       []RoutingAttempt   `json:"attempts,omitempty"`
}
