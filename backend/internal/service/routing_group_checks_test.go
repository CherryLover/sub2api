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

// ---------------------------------------------------------------------------
// 事故 144151 复现：composite 分组 + 选号时刻求值
// ---------------------------------------------------------------------------

var incident144151Selection = time.Date(2026, 12, 10, 3, 15, 17, 0, time.UTC)

// incidentTrace runs one failed selection over pool accounts at the given
// instant, as the OpenAI scheduler would for a composite request.
func incidentTrace(at time.Time, pool []*Account, reasons []string) *RoutingDiagnosis {
	trace := NewRoutingTrace(RoutingTraceMeta{RequestID: "req-144151", GroupID: 6, GroupName: "Composite", Model: "gpt-6.2-sol"})
	trace.now = func() time.Time { return at }
	trace.beginSelection(PlatformComposite)
	trace.beginCandidates(len(pool))
	for i, a := range pool {
		trace.exclude(a, reasons[i])
	}
	trace.finishSelection(nil, false, errors.New("no available OpenAI accounts"))
	return trace.Diagnosis("")
}

func incidentModelLimit(resetAt time.Time) map[string]any {
	return map[string]any{modelRateLimitsKey: map[string]any{
		"gpt-6.2-sol": map[string]any{
			"rate_limited_at":     resetAt.Add(-5 * time.Second).Format(time.RFC3339),
			"rate_limit_reset_at": resetAt.Format(time.RFC3339),
			"reason":              "upstream_429",
			"retry_after_seconds": float64(5),
			"retry_after_source":  "default",
		},
	}}
}

func incidentMembers(g2Extra map[string]any) (g1, jacobs, g2 *Account, members []routingGroupMember) {
	g1, jacobs, g2 = routingSnapshotActive(28), routingSnapshotActive(26), routingSnapshotActive(29)
	g2.Extra = g2Extra
	members = []routingGroupMember{
		routingSnapshotMember(g1),
		routingSnapshotMember(jacobs, AccountSchedulingBlock{Source: AccountSchedulingBlockQuotaAutoPause, Window: "7d", Threshold: 0.95, Utilization: 0.99}),
		routingSnapshotMember(g2),
	}
	return g1, jacobs, g2, members
}

func TestRoutingGroupSnapshotCompositeNeverPlatformMismatch(t *testing.T) {
	g1, jacobs, _, members := incidentMembers(nil)
	d := incidentTrace(incident144151Selection, []*Account{g1, jacobs}, []string{OpsNoAccountReasonExcluded, "quota_auto_pause_7d"})

	attachRoutingGroupSnapshot(context.Background(), d, members, PlatformComposite)

	for _, a := range d.GroupAccounts {
		require.NotEqual(t, RoutingReasonPlatformMismatch, a.Reason, "account %d", a.AccountID)
	}

	// 没有选号标记（旧路径）时，裸 composite 请求平台同样不参与比较。
	bare := &RoutingDiagnosis{GroupID: 6, Model: "gpt-6.2-sol"}
	attachRoutingGroupSnapshot(context.Background(), bare, members, PlatformComposite)
	for _, a := range bare.GroupAccounts {
		require.NotEqual(t, RoutingReasonPlatformMismatch, a.Reason, "account %d", a.AccountID)
	}

	// 调度器真正匹配的平台仍然生效：openai 池里的 anthropic 成员照旧判不匹配。
	anthropic := routingSnapshotActive(40)
	anthropic.Platform = PlatformAnthropic
	attachRoutingGroupSnapshot(context.Background(), d, []routingGroupMember{routingSnapshotMember(anthropic)}, PlatformComposite)
	require.Equal(t, RoutingReasonPlatformMismatch, d.GroupAccounts[0].Reason)
	require.Equal(t, PlatformAnthropic, d.GroupAccounts[0].ReasonDetail)
}

func TestRoutingGroupSnapshotIncidentExpiredCooldownIsSnapshotLag(t *testing.T) {
	g1, jacobs, _, members := incidentMembers(incidentModelLimit(time.Date(2026, 12, 10, 3, 15, 11, 0, time.UTC)))
	d := incidentTrace(incident144151Selection, []*Account{g1, jacobs}, []string{OpsNoAccountReasonExcluded, "quota_auto_pause_7d"})

	attachRoutingGroupSnapshot(context.Background(), d, members, PlatformComposite)

	g2 := routingSnapshotByID(d.GroupAccounts)[29]
	require.Equal(t, RoutingStageNotInPool, g2.Stage)
	require.Equal(t, RoutingReasonNotInSnapshot, g2.Reason, "cooldown had expired by the selection: the pool itself was stale")
	require.Nil(t, g2.CooldownUntil)
	require.Equal(t, incident144151Selection, g2.CapturedAt)
	require.Equal(t, &RoutingAccountChecks{StatusOK: true, QuotaOK: true, ModelSupported: true, HasSlot: true}, g2.Checks)
}

func TestRoutingGroupSnapshotActiveCooldownAtSelectionTime(t *testing.T) {
	resetAt := time.Date(2026, 12, 10, 3, 15, 11, 0, time.UTC)
	g1, jacobs, _, members := incidentMembers(incidentModelLimit(resetAt))
	selection := time.Date(2026, 12, 10, 3, 15, 10, 0, time.UTC)
	d := incidentTrace(selection, []*Account{g1, jacobs}, []string{OpsNoAccountReasonExcluded, "quota_auto_pause_7d"})

	attachRoutingGroupSnapshot(context.Background(), d, members, PlatformComposite)

	g2 := routingSnapshotByID(d.GroupAccounts)[29]
	require.Equal(t, OpsNoAccountReasonModelRateLimited, g2.Reason)
	require.Equal(t, "upstream_429 · retry-after 5s (default)", g2.ReasonDetail)
	require.Equal(t, &resetAt, g2.RecoverAt)
	require.Equal(t, &resetAt, g2.CooldownUntil)
	require.Equal(t, "upstream_429", g2.CooldownReason)
	require.True(t, g2.Checks.ModelCooldown)
	require.Equal(t, selection, g2.CapturedAt)
}

// ---------------------------------------------------------------------------
// 逐项体检、额度读数、排队数
// ---------------------------------------------------------------------------

func TestRoutingGroupSnapshotChecksAndWaiting(t *testing.T) {
	full := routingSnapshotActive(1)
	full.Concurrency = 2
	errored := routingSnapshotActive(2)
	errored.Status = StatusError
	paused := routingSnapshotActive(3)
	paused.Extra = map[string]any{"auto_pause_7d_threshold": 0.9, "codex_7d_used_percent": 97.0}
	unsupported := routingSnapshotActive(4)
	unsupported.Credentials = map[string]any{"model_mapping": map[string]any{"gpt-4o": "gpt-4o"}}
	apiKey := routingSnapshotActive(5)
	apiKey.Type = AccountTypeAPIKey
	apiKey.Extra = map[string]any{"quota_limit": 100.0}

	members := []routingGroupMember{
		{account: full, load: &AccountLoadInfo{AccountID: 1, CurrentConcurrency: 2, WaitingCount: 3}},
		routingSnapshotMember(errored, AccountSchedulingBlock{Source: AccountSchedulingBlockStatus, Status: StatusError}),
		{
			account:      paused,
			scheduling:   AccountSchedulingDiagnosis{Blocks: []AccountSchedulingBlock{{Source: AccountSchedulingBlockQuotaAutoPause, Window: "7d"}}},
			load:         &AccountLoadInfo{AccountID: 3, WaitingCount: 2},
			quotaLimited: true,
		},
		routingSnapshotMember(unsupported),
		{account: apiKey, quotaLimited: routingQuotaLimited(context.Background(), apiKey)},
	}
	d := &RoutingDiagnosis{GroupID: 1, Model: "gpt-5"}
	attachRoutingGroupSnapshot(context.Background(), d, members, PlatformOpenAI)
	got := routingSnapshotByID(d.GroupAccounts)

	require.Equal(t, &RoutingAccountChecks{StatusOK: true, QuotaOK: true, ModelSupported: true}, got[1].Checks, "2/2 busy: no slot")
	require.Equal(t, 3, got[1].LoadWaiting)
	require.False(t, got[2].Checks.StatusOK)
	require.True(t, got[2].Checks.QuotaOK)
	require.Equal(t, &RoutingAccountChecks{StatusOK: true, QuotaLimited: true, ModelSupported: true, HasSlot: true}, got[3].Checks)
	require.Equal(t, 97.0, *got[3].Quota7dUsedPct)
	require.Nil(t, got[3].Quota5hUsedPct)
	require.False(t, got[4].Checks.ModelSupported)
	require.True(t, got[5].Checks.QuotaLimited, "api-key quota_limit counts as a quota window")
	require.Equal(t, 5, d.Summary.Waiting)
	require.Len(t, d.GroupAccounts, len(members), "table lists every member, supported or not")
}

func TestRoutingQuotaUsedPct(t *testing.T) {
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	a := &Account{Extra: map[string]any{
		"codex_5h_used_percent": 42.5,
		"codex_7d_used_percent": 80.0,
		"codex_7d_reset_at":     now.Add(-time.Minute).Format(time.RFC3339),
	}}
	require.Equal(t, 42.5, *routingQuotaUsedPct(a, "5h", now))
	require.Equal(t, 0.0, *routingQuotaUsedPct(a, "7d", now), "window already reset")
	require.Nil(t, routingQuotaUsedPct(&Account{}, "5h", now))
}

func TestParseRoutingModelCooldownShapes(t *testing.T) {
	at := time.Date(2026, 12, 10, 3, 15, 10, 0, time.UTC)
	reset := at.Add(5 * time.Second).Format(time.RFC3339)

	legacy := parseRoutingModelCooldown(map[string]any{"rate_limited_at": at.Add(-time.Second).Format(time.RFC3339), "rate_limit_reset_at": reset}, at)
	require.NotNil(t, legacy)
	require.Equal(t, OpsNoAccountReasonModelRateLimited, legacy.reason)
	require.Nil(t, legacy.retryAfter)
	require.Equal(t, OpsNoAccountReasonModelRateLimited, legacy.detail())

	var entry map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{"rate_limit_reset_at":"`+reset+`","reason":"upstream_502_overloaded","status_code":502,"retry_after_seconds":305,"retry_after_source":"body:headers.retry-after"}`), &entry))
	modern := parseRoutingModelCooldown(entry, at)
	require.NotNil(t, modern)
	require.Equal(t, "upstream_502_overloaded", modern.reason)
	require.Equal(t, 305, *modern.retryAfter)
	require.Equal(t, "upstream_502_overloaded · retry-after 305s (body:headers.retry-after)", modern.detail())

	require.Nil(t, parseRoutingModelCooldown(map[string]any{"rate_limit_reset_at": reset}, at.Add(10*time.Second)), "expired")
	require.Nil(t, parseRoutingModelCooldown(map[string]any{"rate_limited_at": at.Add(2 * time.Second).Format(time.RFC3339), "rate_limit_reset_at": reset}, at), "written after the selection")
	require.Nil(t, parseRoutingModelCooldown(nil, at))
}

// ---------------------------------------------------------------------------
// 选号时刻标记与 ops 写入协程
// ---------------------------------------------------------------------------

func TestRoutingTraceMarksLastSelection(t *testing.T) {
	first := time.Date(2026, 12, 10, 3, 15, 10, 0, time.UTC)
	clock := first
	trace := NewRoutingTrace(RoutingTraceMeta{GroupID: 1})
	trace.now = func() time.Time { return clock }
	trace.beginSelection(PlatformComposite)
	clock = first.Add(7 * time.Second)
	trace.beginSelection(PlatformGrok)
	trace.finishSelection(nil, false, errors.New("none"))

	d := trace.Diagnosis("")
	require.Equal(t, clock, d.snapshotTime(time.Now()))
	require.Equal(t, PlatformGrok, d.snapshotPlatform(PlatformComposite))

	trace.beginSelection(PlatformComposite)
	require.Equal(t, PlatformOpenAI, trace.Diagnosis("").snapshotPlatform(""))
}

func TestOpsServiceRoutingSnapshotEvaluatesAtSelectionTime(t *testing.T) {
	selection := time.Now().Add(-10 * time.Second)
	until := selection.Add(2 * time.Second) // 选号时仍在封锁，写入时早已到期
	blocked := *routingSnapshotActive(7)
	blocked.TempUnschedulableUntil = &until
	blocked.TempUnschedulableReason = "upstream 401"
	repo := &routingGroupRepoStub{calls: map[int64]int{}, accounts: map[int64][]Account{1: {blocked}}}
	svc := &OpsService{accountRepo: repo}

	trace := NewRoutingTrace(RoutingTraceMeta{GroupID: 1, Model: "gpt-5"})
	trace.now = func() time.Time { return selection }
	trace.beginSelection(PlatformOpenAI)
	trace.finishSelection(nil, false, errors.New("none"))
	e := &OpsInsertErrorLogInput{Platform: PlatformOpenAI, RoutingDiagnosis: trace.Diagnosis("")}

	svc.attachRoutingGroupSnapshots(context.Background(), []*OpsInsertErrorLogInput{e})

	row := e.RoutingDiagnosis.GroupAccounts[0]
	require.Equal(t, RoutingReasonTempUnschedulable, row.Reason)
	require.Equal(t, "upstream 401", row.ReasonDetail)
	require.False(t, row.Checks.StatusOK)
	require.Equal(t, selection.UTC(), row.CapturedAt)
}
