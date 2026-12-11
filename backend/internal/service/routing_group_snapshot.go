package service

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"
)

// ============================================================================
// 分组全量账号快照
// ----------------------------------------------------------------------------
// 选号诊断里的 candidates 只覆盖进过调度候选池的账号。失败请求落库前，ops
// 写入协程再把「分组全部成员」叠上去：进池的沿用调度关卡结论，没进池的按账号
// 在「最后一次选号时刻」的状态（DiagnoseAccountScheduling 同一套判定，时间窗
// 按选号时刻求值）给出原因与恢复时间，尝试过的关联 attempts 序号；每行再附
// 逐项体检（routing_group_checks.go）。纯函数，不做 I/O；取数见
// ops_routing_group_snapshot.go，选号时刻见 routing_selection_capture.go。
// ============================================================================

// Values of RoutingGroupAccount.Stage, ordered from most to least involved.
const (
	RoutingStageChosen    = "chosen"      // 最终承接
	RoutingStageTried     = "tried"       // 尝试过且失败
	RoutingStageEligible  = "eligible"    // 可承接但未被尝试
	RoutingStageRejected  = "rejected"    // 进池但被某个关卡拒绝
	RoutingStageNotInPool = "not_in_pool" // 分组成员但未进入候选池
)

// Reasons for group members, on top of the scheduler filter codes.
const (
	RoutingReasonAccountStatusError = "account_status_error"
	RoutingReasonAccountDisabled    = "account_disabled"
	RoutingReasonPlatformMismatch   = "platform_mismatch"
	RoutingReasonTempUnschedulable  = "temp_unschedulable"
	RoutingReasonRateLimited        = "rate_limited"
	RoutingReasonOverloaded         = "overloaded"
	RoutingReasonQuotaAutoPause     = "quota_auto_pause"
	RoutingReasonConcurrencyFull    = "concurrency_full"
	RoutingReasonNotEvaluated       = "not_evaluated" // 状态正常但本次选号没有评估到它
	// 选号时刻状态正常、平台与模型都对得上，却不在调度器候选池里：调度快照
	// 没跟上账号状态（时间窗到期后分桶未重建），或被调度阈值预过滤。
	RoutingReasonNotInSnapshot = "not_in_snapshot"
)

const (
	RoutingGroupSnapshotMaxAccounts = 200
	routingGroupReasonDetailMaxLen  = 256
)

// RoutingGroupSummary counts group members per funnel step.
type RoutingGroupSummary struct {
	Total    int `json:"total"`
	InPool   int `json:"in_pool"`
	Eligible int `json:"eligible"`
	Tried    int `json:"tried"`
	Waiting  int `json:"waiting"` // sum of LoadWaiting
}

// RoutingGroupAccount is one group member and why it did (not) serve.
type RoutingGroupAccount struct {
	AccountID    int64      `json:"account_id"`
	AccountName  string     `json:"account_name"`
	Platform     string     `json:"platform,omitempty"`
	Status       string     `json:"status"`
	Schedulable  bool       `json:"schedulable"`
	Stage        string     `json:"stage"`
	Reason       string     `json:"reason,omitempty"`
	ReasonDetail string     `json:"reason_detail,omitempty"`
	RecoverAt    *time.Time `json:"recover_at,omitempty"`
	LoadCurrent  int        `json:"load_current"`
	LoadMax      int        `json:"load_max"`
	Attempts     []int      `json:"attempts,omitempty"`

	Checks         *RoutingAccountChecks `json:"checks,omitempty"`
	Quota5hUsedPct *float64              `json:"quota_5h_used_pct,omitempty"`
	Quota7dUsedPct *float64              `json:"quota_7d_used_pct,omitempty"`
	LoadWaiting    int                   `json:"load_waiting"`             // gateway-local waiting count
	CooldownUntil  *time.Time            `json:"cooldown_until,omitempty"` // model cooldown for the request model
	CooldownReason string                `json:"cooldown_reason,omitempty"`
	// CapturedAt is the instant the row describes: the request's last
	// selection call (time windows are evaluated as of it).
	CapturedAt time.Time `json:"captured_at"`
}

// routingGroupMember is one group account with its state at snapshot time.
type routingGroupMember struct {
	account      *Account
	scheduling   AccountSchedulingDiagnosis
	load         *AccountLoadInfo
	quotaLimited bool
}

// routingVerdict is the reason a member did not serve.
type routingVerdict struct {
	reason    string
	detail    string
	recoverAt *time.Time
}

var routingStageRank = map[string]int{
	RoutingStageChosen:    0,
	RoutingStageTried:     1,
	RoutingStageEligible:  2,
	RoutingStageRejected:  3,
	RoutingStageNotInPool: 4,
}

// routingBlockReasons maps scheduling block sources to group member reasons.
// The status block is handled separately (error vs disabled).
var routingBlockReasons = map[string]string{
	AccountSchedulingBlockManualUnschedulable: OpsNoAccountReasonNotSchedulable,
	AccountSchedulingBlockExpired:             OpsNoAccountReasonNotSchedulable,
	AccountSchedulingBlockQuotaExceeded:       OpsNoAccountReasonNotSchedulable,
	AccountSchedulingBlockOverloaded:          RoutingReasonOverloaded,
	AccountSchedulingBlockRateLimited:         RoutingReasonRateLimited,
	AccountSchedulingBlockTempUnschedulable:   RoutingReasonTempUnschedulable,
	AccountSchedulingBlockRuntime:             "runtime_blocked",
	AccountSchedulingBlockProxyQuarantine:     "proxy_stream_quarantined",
	AccountSchedulingBlockQuotaAutoPause:      RoutingReasonQuotaAutoPause,
	AccountSchedulingBlockModelRuntime:        OpsNoAccountReasonModelRateLimited,
	AccountSchedulingBlockGrokModelQuota:      "grok_model_quota_block",
	AccountSchedulingBlockGrokTeamRateLimit:   "grok_team_model_rate_limit",
}

// routingGroupIndex joins the trace (candidates / attempts) to group members.
type routingGroupIndex struct {
	candidates   map[int64]RoutingCandidate
	attempts     map[int64][]int
	served       map[int64]bool
	model        string
	platform     string
	at           time.Time
	poolComplete bool
}

// attachRoutingGroupSnapshot fills d.Summary and d.GroupAccounts with every
// member, evaluated as of d's last selection call. platform is the request
// platform (see snapshotPlatform); empty skips the platform check.
func attachRoutingGroupSnapshot(ctx context.Context, d *RoutingDiagnosis, members []routingGroupMember, platform string) {
	if d == nil || len(members) == 0 {
		return
	}
	idx := newRoutingGroupIndex(d, platform)
	accounts := make([]RoutingGroupAccount, 0, len(members))
	for _, m := range members {
		accounts = append(accounts, idx.describe(ctx, m))
	}
	sort.SliceStable(accounts, func(i, j int) bool {
		return routingStageRank[accounts[i].Stage] < routingStageRank[accounts[j].Stage]
	})
	d.Summary = summarizeRoutingGroup(accounts)
	d.GroupAccounts = accounts[:minInt(len(accounts), RoutingGroupSnapshotMaxAccounts)]
}

// routingPartialSnapshotStages are the rows a partial snapshot keeps: members
// that could not serve and carry a reason worth showing.
var routingPartialSnapshotStages = map[string]bool{
	RoutingStageTried:     true,
	RoutingStageRejected:  true,
	RoutingStageNotInPool: true,
}

// trimRoutingGroupSnapshot keeps only unhealthy members; Summary stays full.
func trimRoutingGroupSnapshot(d *RoutingDiagnosis) {
	kept := make([]RoutingGroupAccount, 0, len(d.GroupAccounts))
	for _, a := range d.GroupAccounts {
		if routingPartialSnapshotStages[a.Stage] {
			kept = append(kept, a)
		}
	}
	d.GroupAccounts = kept
	d.GroupAccountsPartial = true
}

func newRoutingGroupIndex(d *RoutingDiagnosis, platform string) routingGroupIndex {
	idx := routingGroupIndex{
		candidates:   make(map[int64]RoutingCandidate),
		attempts:     make(map[int64][]int),
		served:       make(map[int64]bool),
		model:        d.snapshotModel(),
		platform:     d.snapshotPlatform(platform),
		at:           d.snapshotTime(time.Now()),
		poolComplete: d.poolFullyTraced(),
	}
	for _, c := range d.allCandidates() {
		idx.candidates[c.AccountID] = c
	}
	for _, a := range d.allAttempts() {
		idx.attempts[a.AccountID] = append(idx.attempts[a.AccountID], a.Attempt)
		idx.served[a.AccountID] = a.Next == ""
	}
	return idx
}

func (x routingGroupIndex) describe(ctx context.Context, m routingGroupMember) RoutingGroupAccount {
	cooldown := x.cooldownOf(ctx, m)
	row := x.baseRow(ctx, m, cooldown)
	x.addReadings(&row, m, cooldown)
	return row
}

// cooldownOf is the model cooldown at the selection time: the stored entry,
// else the scheduler's own model_rate_limited verdict for an in-pool member.
func (x routingGroupIndex) cooldownOf(ctx context.Context, m routingGroupMember) *routingModelCooldown {
	if c := routingModelCooldownAt(ctx, m.account, x.model, m.scheduling.Blocks, x.at); c != nil {
		return c
	}
	c, inPool := x.candidates[m.account.ID]
	return routingCandidateCooldown(c, inPool)
}

// baseRow is the identity, funnel stage and verdict of a member.
func (x routingGroupIndex) baseRow(ctx context.Context, m routingGroupMember, cooldown *routingModelCooldown) RoutingGroupAccount {
	a := m.account
	stage := x.stageOf(a.ID)
	verdict := x.verdictOf(ctx, m, stage, cooldown)
	return RoutingGroupAccount{
		AccountID:    a.ID,
		AccountName:  a.Name,
		Platform:     a.Platform,
		Status:       a.Status,
		Schedulable:  a.Schedulable,
		Stage:        stage,
		Reason:       verdict.reason,
		ReasonDetail: truncateRoutingText(verdict.detail, routingGroupReasonDetailMaxLen),
		RecoverAt:    verdict.recoverAt,
		Attempts:     x.attempts[a.ID],
	}
}

// addReadings fills the selection-time readings: load, quota, cooldown, checks.
func (x routingGroupIndex) addReadings(row *RoutingGroupAccount, m routingGroupMember, cooldown *routingModelCooldown) {
	row.LoadCurrent, row.LoadMax = x.loadCurrent(m), m.account.EffectiveLoadFactor()
	if m.load != nil {
		row.LoadWaiting = m.load.WaitingCount
	}
	row.Quota5hUsedPct = routingQuotaUsedPct(m.account, "5h", x.at)
	row.Quota7dUsedPct = routingQuotaUsedPct(m.account, "7d", x.at)
	if cooldown != nil {
		row.CooldownUntil, row.CooldownReason = &cooldown.until, cooldown.reason
	}
	row.CapturedAt = x.at.UTC()
	row.Checks = routingAccountChecks(m, *row, x.model, cooldown != nil)
}

func (x routingGroupIndex) stageOf(id int64) string {
	if x.served[id] {
		return RoutingStageChosen
	}
	if len(x.attempts[id]) > 0 {
		return RoutingStageTried
	}
	c, inPool := x.candidates[id]
	switch {
	case !inPool:
		return RoutingStageNotInPool
	case c.Chosen:
		return RoutingStageChosen
	case c.Reason == "" || c.Reason == RoutingReasonNotSelected:
		return RoutingStageEligible
	default:
		return RoutingStageRejected
	}
}

// verdictOf explains a member: in-pool members reuse the scheduler gate
// result, the rest are explained from their state at the selection time.
func (x routingGroupIndex) verdictOf(ctx context.Context, m routingGroupMember, stage string, cooldown *routingModelCooldown) routingVerdict {
	switch stage {
	case RoutingStageRejected:
		c := x.candidates[m.account.ID]
		return routingVerdict{reason: routingCandidateReason(c.Reason), recoverAt: c.RecoverAt}
	case RoutingStageNotInPool:
		return x.notInPoolVerdict(ctx, m, cooldown)
	default:
		return routingVerdict{}
	}
}

func routingCandidateReason(reason string) string {
	if reason == RoutingReasonCapacityFull {
		return RoutingReasonConcurrencyFull
	}
	return reason
}

// notInPoolVerdict picks the first reason in priority order: account status,
// platform, scheduling blocks (in DiagnoseAccountScheduling order), model
// support, model cooldown; a member with none of them that the fully traced
// pool still lacks was dropped by the scheduler snapshot itself.
func (x routingGroupIndex) notInPoolVerdict(ctx context.Context, m routingGroupMember, cooldown *routingModelCooldown) routingVerdict {
	a := m.account
	if v, ok := routingStatusVerdict(a); ok {
		return v
	}
	if x.platformMismatch(a) {
		return routingVerdict{reason: RoutingReasonPlatformMismatch, detail: a.Platform}
	}
	scopes := routingModelScopes(ctx, a, x.model)
	for _, b := range m.scheduling.Blocks {
		if v, ok := x.blockVerdict(b, scopes); ok {
			return v
		}
	}
	if x.model != "" && !a.IsModelSupported(x.model) {
		return routingVerdict{reason: OpsNoAccountReasonModelNotSupported}
	}
	if cooldown != nil {
		return routingVerdict{reason: OpsNoAccountReasonModelRateLimited, detail: cooldown.detail(), recoverAt: &cooldown.until}
	}
	if x.poolComplete {
		return routingVerdict{reason: RoutingReasonNotInSnapshot, detail: "schedulable at selection time but absent from the scheduler pool"}
	}
	return routingVerdict{reason: RoutingReasonNotEvaluated}
}

// platformMismatch approximates the scheduler platform gate; antigravity
// accounts with mixed scheduling may serve other platforms. x.platform is the
// scheduler-normalized platform, never "composite" (product rule 5).
func (x routingGroupIndex) platformMismatch(a *Account) bool {
	return x.platform != "" && a.Platform != x.platform && !a.IsMixedSchedulingEnabled()
}

func routingStatusVerdict(a *Account) (routingVerdict, bool) {
	switch {
	case a.IsActive():
		return routingVerdict{}, false
	case a.Status == StatusError:
		return routingVerdict{reason: RoutingReasonAccountStatusError, detail: a.ErrorMessage}, true
	default:
		return routingVerdict{reason: RoutingReasonAccountDisabled, detail: a.Status}, true
	}
}

// blockVerdict maps a scheduling block to a verdict. Model-scoped blocks are
// keyed by the account-mapped model, so they match against scopes
// (routingModelScopes), never the raw request model.
func (x routingGroupIndex) blockVerdict(b AccountSchedulingBlock, scopes []string) (routingVerdict, bool) {
	reason, known := routingBlockReasons[b.Source]
	if !known {
		return routingVerdict{}, false
	}
	if _, modelScoped := modelScopedSchedulingBlockSources[b.Source]; modelScoped && !slices.Contains(scopes, b.Model) {
		return routingVerdict{}, false
	}
	if b.Source == AccountSchedulingBlockQuotaAutoPause && b.Window != "" {
		reason += "_" + b.Window
	}
	return routingVerdict{reason: reason, detail: routingBlockDetail(b), recoverAt: b.Until}, true
}

func routingBlockDetail(b AccountSchedulingBlock) string {
	switch b.Source {
	case AccountSchedulingBlockQuotaAutoPause:
		return fmt.Sprintf("%s window used %.0f%% (threshold %.0f%%)", b.Window, b.Utilization*100, b.Threshold*100)
	case AccountSchedulingBlockExpired, AccountSchedulingBlockQuotaExceeded:
		return b.Source
	default:
		return b.Reason
	}
}

func (x routingGroupIndex) loadCurrent(m routingGroupMember) int {
	if m.load != nil {
		return m.load.CurrentConcurrency
	}
	return x.candidates[m.account.ID].LoadCurrent
}

func summarizeRoutingGroup(accounts []RoutingGroupAccount) *RoutingGroupSummary {
	s := &RoutingGroupSummary{Total: len(accounts)}
	for _, a := range accounts {
		rank := routingStageRank[a.Stage]
		if rank < routingStageRank[RoutingStageNotInPool] {
			s.InPool++
		}
		if rank <= routingStageRank[RoutingStageEligible] {
			s.Eligible++
		}
		if rank <= routingStageRank[RoutingStageTried] {
			s.Tried++
		}
		s.Waiting += a.LoadWaiting
	}
	return s
}
