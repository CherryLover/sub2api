//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func routingSnapshotMember(a *Account, blocks ...AccountSchedulingBlock) routingGroupMember {
	return routingGroupMember{account: a, scheduling: AccountSchedulingDiagnosis{Schedulable: len(blocks) == 0, Blocks: blocks}}
}

func routingSnapshotActive(id int64) *Account {
	return &Account{ID: id, Name: "acc", Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 5}
}

func routingSnapshotByID(accounts []RoutingGroupAccount) map[int64]RoutingGroupAccount {
	out := make(map[int64]RoutingGroupAccount, len(accounts))
	for _, a := range accounts {
		out[a.AccountID] = a
	}
	return out
}

func TestAttachRoutingGroupSnapshotStagesAndReasons(t *testing.T) {
	recoverAt := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	d := &RoutingDiagnosis{
		GroupID: 9,
		Model:   "gpt-5",
		Candidates: []RoutingCandidate{
			{AccountID: 1, Reason: OpsNoAccountReasonModelRateLimited, RecoverAt: &recoverAt},
			{AccountID: 2, Reason: RoutingReasonNotSelected, LoadCurrent: 4},
			{AccountID: 3, Reason: RoutingReasonCapacityFull},
			{AccountID: 4, Reason: OpsNoAccountReasonExcluded},
		},
		Attempts: []RoutingAttempt{
			{Attempt: 1, AccountID: 4, StatusCode: 429, Next: RoutingNextSwitch},
			{Attempt: 2, AccountID: 12, StatusCode: 200},
			{Attempt: 3, AccountID: 4, StatusCode: 502, Next: RoutingNextGiveUp},
		},
	}

	errored := routingSnapshotActive(5)
	errored.Status = StatusError
	errored.ErrorMessage = "upstream 401 unauthorized"
	disabled := routingSnapshotActive(6)
	disabled.Status = StatusDisabled
	manual := routingSnapshotActive(7)
	manual.Schedulable = false
	anthropic := routingSnapshotActive(8)
	anthropic.Platform = PlatformAnthropic
	mixed := routingSnapshotActive(13)
	mixed.Platform = PlatformAntigravity
	mixed.Extra = map[string]any{"mixed_scheduling": true}

	members := []routingGroupMember{
		routingSnapshotMember(routingSnapshotActive(1)),
		{account: routingSnapshotActive(2), load: &AccountLoadInfo{AccountID: 2, CurrentConcurrency: 1}},
		routingSnapshotMember(routingSnapshotActive(3)),
		routingSnapshotMember(routingSnapshotActive(4)),
		routingSnapshotMember(errored, AccountSchedulingBlock{Source: AccountSchedulingBlockStatus, Status: StatusError}),
		routingSnapshotMember(disabled, AccountSchedulingBlock{Source: AccountSchedulingBlockStatus, Status: StatusDisabled}),
		routingSnapshotMember(manual, AccountSchedulingBlock{Source: AccountSchedulingBlockManualUnschedulable}),
		routingSnapshotMember(anthropic),
		routingSnapshotMember(routingSnapshotActive(9), AccountSchedulingBlock{
			Source: AccountSchedulingBlockTempUnschedulable, Until: &recoverAt, Reason: "upstream 529",
		}),
		routingSnapshotMember(routingSnapshotActive(10), AccountSchedulingBlock{
			Source: AccountSchedulingBlockQuotaAutoPause, Window: "5h", Threshold: 0.9, Utilization: 0.95,
		}),
		routingSnapshotMember(routingSnapshotActive(11),
			AccountSchedulingBlock{Source: AccountSchedulingBlockModelRuntime, Model: "other-model", Until: &recoverAt},
		),
		routingSnapshotMember(routingSnapshotActive(12)),
		routingSnapshotMember(mixed, AccountSchedulingBlock{Source: AccountSchedulingBlockModelRuntime, Model: "gpt-5", Until: &recoverAt}),
	}

	attachRoutingGroupSnapshot(context.Background(), d, members, PlatformOpenAI)

	require.Len(t, d.GroupAccounts, len(members))
	got := routingSnapshotByID(d.GroupAccounts)
	tests := []struct {
		id        int64
		stage     string
		reason    string
		detail    string
		recoverAt *time.Time
	}{
		{id: 1, stage: RoutingStageRejected, reason: OpsNoAccountReasonModelRateLimited, recoverAt: &recoverAt},
		{id: 2, stage: RoutingStageEligible},
		{id: 3, stage: RoutingStageRejected, reason: RoutingReasonConcurrencyFull},
		{id: 4, stage: RoutingStageTried},
		{id: 5, stage: RoutingStageNotInPool, reason: RoutingReasonAccountStatusError, detail: "upstream 401 unauthorized"},
		{id: 6, stage: RoutingStageNotInPool, reason: RoutingReasonAccountDisabled, detail: StatusDisabled},
		{id: 7, stage: RoutingStageNotInPool, reason: OpsNoAccountReasonNotSchedulable},
		{id: 8, stage: RoutingStageNotInPool, reason: RoutingReasonPlatformMismatch, detail: PlatformAnthropic},
		{id: 9, stage: RoutingStageNotInPool, reason: RoutingReasonTempUnschedulable, detail: "upstream 529", recoverAt: &recoverAt},
		{id: 10, stage: RoutingStageNotInPool, reason: "quota_auto_pause_5h", detail: "5h window used 95% (threshold 90%)"},
		{id: 11, stage: RoutingStageNotInPool, reason: RoutingReasonNotEvaluated},
		{id: 12, stage: RoutingStageChosen},
		{id: 13, stage: RoutingStageNotInPool, reason: OpsNoAccountReasonModelRateLimited, recoverAt: &recoverAt},
	}
	for _, tc := range tests {
		a := got[tc.id]
		require.Equal(t, tc.stage, a.Stage, "account %d stage", tc.id)
		require.Equal(t, tc.reason, a.Reason, "account %d reason", tc.id)
		require.Equal(t, tc.detail, a.ReasonDetail, "account %d detail", tc.id)
		require.Equal(t, tc.recoverAt, a.RecoverAt, "account %d recover_at", tc.id)
	}

	require.Equal(t, []int{1, 3}, got[4].Attempts)
	require.Equal(t, []int{2}, got[12].Attempts)
	require.Nil(t, got[1].Attempts)
	require.Equal(t, 1, got[2].LoadCurrent, "live load wins over the candidate snapshot")
	require.Equal(t, 5, got[2].LoadMax)
	require.Equal(t, StatusError, got[5].Status)
	require.False(t, got[7].Schedulable)

	require.Equal(t, &RoutingGroupSummary{Total: 13, InPool: 5, Eligible: 3, Tried: 2}, d.Summary)
	require.Equal(t, RoutingStageChosen, d.GroupAccounts[0].Stage)
	require.Equal(t, RoutingStageTried, d.GroupAccounts[1].Stage)
	require.Equal(t, RoutingStageNotInPool, d.GroupAccounts[len(d.GroupAccounts)-1].Stage)
}

func TestAttachRoutingGroupSnapshotModelNotSupported(t *testing.T) {
	a := routingSnapshotActive(1)
	a.Credentials = map[string]any{"model_mapping": map[string]any{"gpt-4o": "gpt-4o"}}
	d := &RoutingDiagnosis{GroupID: 1, Model: "claude-opus"}
	attachRoutingGroupSnapshot(context.Background(), d, []routingGroupMember{routingSnapshotMember(a)}, "")
	require.Equal(t, OpsNoAccountReasonModelNotSupported, d.GroupAccounts[0].Reason)
}

func TestAttachRoutingGroupSnapshotCapsAndTracedCandidates(t *testing.T) {
	total := RoutingGroupSnapshotMaxAccounts + 50
	members := make([]routingGroupMember, 0, total)
	for i := 1; i <= total; i++ {
		members = append(members, routingSnapshotMember(routingSnapshotActive(int64(i))))
	}
	d := &RoutingDiagnosis{
		GroupID:    1,
		Candidates: []RoutingCandidate{{AccountID: int64(total), Reason: RoutingReasonNotSelected}},
		traced: []RoutingCandidate{
			{AccountID: int64(total), Reason: RoutingReasonNotSelected},
			{AccountID: int64(total - 1), Reason: OpsNoAccountReasonNotSchedulable},
		},
	}
	attachRoutingGroupSnapshot(context.Background(), d, members, "")

	require.Len(t, d.GroupAccounts, RoutingGroupSnapshotMaxAccounts)
	require.Equal(t, total, d.Summary.Total)
	require.Equal(t, 2, d.Summary.InPool, "traced candidates beyond the stored cap still count")
	require.Equal(t, int64(total), d.GroupAccounts[0].AccountID, "in-pool members survive the cap")
	require.Equal(t, int64(total-1), d.GroupAccounts[1].AccountID)
}

func TestAttachRoutingGroupSnapshotNoop(t *testing.T) {
	attachRoutingGroupSnapshot(context.Background(), nil, []routingGroupMember{routingSnapshotMember(routingSnapshotActive(1))}, "")
	d := &RoutingDiagnosis{GroupID: 1}
	attachRoutingGroupSnapshot(context.Background(), d, nil, "")
	require.Nil(t, d.Summary)
	require.Nil(t, d.GroupAccounts)
}

func TestRoutingGroupSnapshotJSONShape(t *testing.T) {
	trace := NewRoutingTrace(RoutingTraceMeta{RequestID: "req", GroupID: 3, Model: "gpt-5"})
	trace.beginCandidates(1)
	trace.exclude(&Account{ID: 1, Name: "a"}, OpsNoAccountReasonNotSchedulable)
	trace.finishSelection(nil, false, errors.New("no available accounts"))
	d := trace.Diagnosis("")
	require.Len(t, d.traced, 1)

	attachRoutingGroupSnapshot(context.Background(), d, []routingGroupMember{routingSnapshotMember(routingSnapshotActive(1))}, "")
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	var shape map[string]any
	require.NoError(t, json.Unmarshal(raw, &shape))
	require.Contains(t, shape, "summary")
	require.Contains(t, shape, "group_accounts")
	require.NotContains(t, shape, "traced")
	account := shape["group_accounts"].([]any)[0].(map[string]any)
	for _, key := range []string{"account_id", "account_name", "platform", "status", "schedulable", "stage", "reason", "load_current", "load_max"} {
		require.Contains(t, account, key)
	}

	var decoded RoutingDiagnosis
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Equal(t, d.Summary, decoded.Summary)
	require.Equal(t, d.GroupAccounts, decoded.GroupAccounts)
}

// ---------------------------------------------------------------------------
// OpsService side: batching, caching, skipping.
// ---------------------------------------------------------------------------

type routingGroupRepoStub struct {
	AccountRepository
	calls    map[int64]int
	accounts map[int64][]Account
	err      error
}

func (r *routingGroupRepoStub) ListAllWithFilters(_ context.Context, _, _, _, _ string, groupID int64, _ string) ([]Account, error) {
	r.calls[groupID]++
	return r.accounts[groupID], r.err
}

func TestOpsServiceAttachRoutingGroupSnapshots(t *testing.T) {
	repo := &routingGroupRepoStub{
		calls: map[int64]int{},
		accounts: map[int64][]Account{
			1: {*routingSnapshotActive(11), *routingSnapshotActive(12)},
			2: {*routingSnapshotActive(21)},
		},
	}
	svc := &OpsService{accountRepo: repo}
	entry := func(groupID int64) *OpsInsertErrorLogInput {
		return &OpsInsertErrorLogInput{Platform: PlatformOpenAI, RoutingDiagnosis: &RoutingDiagnosis{GroupID: groupID}}
	}
	prefilled := entry(1)
	prefilled.RoutingDiagnosis.GroupAccounts = []RoutingGroupAccount{}
	entries := []*OpsInsertErrorLogInput{entry(1), entry(1), entry(2), entry(0), {}, nil, prefilled}

	svc.attachRoutingGroupSnapshots(context.Background(), entries)

	require.Equal(t, map[int64]int{1: 1, 2: 1}, repo.calls, "one query per group per batch")
	require.Len(t, entries[0].RoutingDiagnosis.GroupAccounts, 2)
	require.Len(t, entries[1].RoutingDiagnosis.GroupAccounts, 2)
	require.Len(t, entries[2].RoutingDiagnosis.GroupAccounts, 1)
	require.Nil(t, entries[3].RoutingDiagnosis.GroupAccounts)
	require.Empty(t, prefilled.RoutingDiagnosis.GroupAccounts)
	require.Equal(t, RoutingReasonNotEvaluated, entries[0].RoutingDiagnosis.GroupAccounts[0].Reason)
	require.False(t, entries[0].RoutingDiagnosis.GroupAccountsPartial, "first entry of a group stores the full snapshot")
	require.True(t, entries[1].RoutingDiagnosis.GroupAccountsPartial, "same group within the interval is trimmed")
	require.False(t, entries[2].RoutingDiagnosis.GroupAccountsPartial, "gate is per group")
	require.False(t, prefilled.RoutingDiagnosis.GroupAccountsPartial)

	svc.attachRoutingGroupSnapshots(context.Background(), []*OpsInsertErrorLogInput{entry(1)})
	require.Equal(t, 1, repo.calls[1], "fresh cache serves the next batch")
}

func TestOpsServiceAttachRoutingGroupSnapshotsLoadError(t *testing.T) {
	repo := &routingGroupRepoStub{calls: map[int64]int{}, err: errors.New("db down")}
	svc := &OpsService{accountRepo: repo}
	e := &OpsInsertErrorLogInput{RoutingDiagnosis: &RoutingDiagnosis{GroupID: 5}}
	svc.attachRoutingGroupSnapshots(context.Background(), []*OpsInsertErrorLogInput{e})
	require.Nil(t, e.RoutingDiagnosis.GroupAccounts)
	require.Nil(t, e.RoutingDiagnosis.Summary)

	var nilSvc *OpsService
	nilSvc.attachRoutingGroupSnapshots(context.Background(), []*OpsInsertErrorLogInput{e})
}

func TestRoutingGroupAccountsCacheExpiry(t *testing.T) {
	var c routingGroupAccountsCache
	now := time.Now()
	_, ok := c.get(1, now)
	require.False(t, ok)
	c.put(1, []Account{{ID: 1}}, now)
	got, ok := c.get(1, now.Add(routingGroupAccountsCacheTTL))
	require.True(t, ok)
	require.Len(t, got, 1)
	_, ok = c.get(1, now.Add(routingGroupAccountsCacheTTL+time.Millisecond))
	require.False(t, ok)
}

func TestTrimRoutingGroupSnapshotKeepsUnhealthyRows(t *testing.T) {
	d := &RoutingDiagnosis{
		Summary: &RoutingGroupSummary{Total: 5},
		GroupAccounts: []RoutingGroupAccount{
			{AccountID: 1, Stage: RoutingStageChosen},
			{AccountID: 2, Stage: RoutingStageTried},
			{AccountID: 3, Stage: RoutingStageEligible},
			{AccountID: 4, Stage: RoutingStageRejected},
			{AccountID: 5, Stage: RoutingStageNotInPool},
		},
	}
	trimRoutingGroupSnapshot(d)
	require.True(t, d.GroupAccountsPartial)
	require.Equal(t, 5, d.Summary.Total, "summary stays full")
	ids := make([]int64, 0, len(d.GroupAccounts))
	for _, a := range d.GroupAccounts {
		ids = append(ids, a.AccountID)
	}
	require.Equal(t, []int64{2, 4, 5}, ids)

	healthy := &RoutingDiagnosis{GroupAccounts: []RoutingGroupAccount{{AccountID: 1, Stage: RoutingStageEligible}}}
	trimRoutingGroupSnapshot(healthy)
	raw, err := json.Marshal(healthy)
	require.NoError(t, err)
	require.NotContains(t, string(raw), `"group_accounts":`)
	require.Contains(t, string(raw), `"group_accounts_partial":true`)
}

func TestRoutingGroupSnapshotGateInterval(t *testing.T) {
	var g routingGroupSnapshotGate
	now := time.Now()
	require.True(t, g.allowFull(1, now))
	require.False(t, g.allowFull(1, now.Add(routingGroupFullSnapshotInterval-time.Millisecond)))
	require.True(t, g.allowFull(2, now), "gate is per group")
	require.True(t, g.allowFull(1, now.Add(routingGroupFullSnapshotInterval)))
}

func TestRoutingGroupSnapshotGateIsBounded(t *testing.T) {
	var g routingGroupSnapshotGate
	now := time.Now()
	for id := int64(1); id <= routingGroupFullSnapshotMaxGroups+10; id++ {
		require.True(t, g.allowFull(id, now))
	}
	require.LessOrEqual(t, len(g.last), routingGroupFullSnapshotMaxGroups)
}

func TestRoutingDiagnosisEstimatedBytesCountsTraced(t *testing.T) {
	var nilDiag *RoutingDiagnosis
	require.Zero(t, nilDiag.EstimatedBytes())

	traced := make([]RoutingCandidate, 50)
	capped := &RoutingDiagnosis{Candidates: traced[:5], traced: traced}
	decoded := &RoutingDiagnosis{Candidates: traced[:5]}
	require.Greater(t, capped.EstimatedBytes(), decoded.EstimatedBytes())
	require.Equal(t, 128+5*192, decoded.EstimatedBytes())
}

// 生产案例：截断后的 attempts 从 #5 开始，tried 却必须按完整记录统计。
func TestRoutingGroupSnapshotTriedUsesFullAttempts(t *testing.T) {
	for _, tc := range []struct {
		name               string
		accounts, attempts int
	}{
		{name: "4x4", accounts: 4, attempts: 4},
		{name: "7x4 beyond cap", accounts: 7, attempts: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trace := NewRoutingTrace(RoutingTraceMeta{RequestID: "req-tried"})
			recordRoutingAttempts(trace, tc.accounts, tc.attempts)
			d := trace.Diagnosis("")
			require.NotNil(t, d)

			members := make([]routingGroupMember, 0, tc.accounts)
			for id := int64(1); id <= int64(tc.accounts); id++ {
				members = append(members, routingSnapshotMember(routingSnapshotActive(id)))
			}
			attachRoutingGroupSnapshot(context.Background(), d, members, "")

			require.Equal(t, tc.accounts, d.Summary.Tried)
			first := routingSnapshotByID(d.GroupAccounts)[1]
			require.Equal(t, RoutingStageTried, first.Stage)
			require.Equal(t, []int{1, 2, 3, 4}, first.Attempts)
		})
	}
}
