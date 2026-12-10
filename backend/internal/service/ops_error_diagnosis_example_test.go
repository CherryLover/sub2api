//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// 示例即契约：输出由 CI 逐字校验，同时作为前后端联调的 JSON 样例。

func Example_routingDiagnosisGroupSnapshot() {
	recoverAt := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	account := func(id int64, name string) *Account {
		return &Account{ID: id, Name: name, Platform: PlatformOpenAI, Status: StatusActive, Schedulable: true, Concurrency: 5}
	}
	d := &RoutingDiagnosis{
		GroupID:   3,
		GroupName: "codex-pool",
		Model:     "gpt-5",
		PoolSize:  2,
		Candidates: []RoutingCandidate{
			{AccountID: 1, AccountName: "acc-a", Platform: PlatformOpenAI, Reason: OpsNoAccountReasonExcluded},
			{
				AccountID:   2,
				AccountName: "acc-b",
				Platform:    PlatformOpenAI,
				Checks:      map[string]bool{RoutingGatePlatform: true, RoutingGateSchedulable: true, RoutingGateQuota: false},
				Reason:      OpsNoAccountReasonModelRateLimited,
				RecoverAt:   &recoverAt,
			},
		},
		Attempts: []RoutingAttempt{{
			Attempt:         1,
			AccountID:       1,
			AccountName:     "acc-a",
			StatusCode:      429,
			DurationMs:      812,
			Next:            RoutingNextSwitch,
			ErrorKind:       RoutingErrorKindRateLimit,
			UpstreamMessage: "Rate limit reached for gpt-5",
		}},
		Reason: OpsNoAccountReasonExcluded,
		Raw:    "no available accounts (pool=2, filtered: excluded=1 model_rate_limited=1)",
		// 最后一次选号：2026-12-09 09:59:30Z，调度器按 openai 平台匹配。
		selection: routingSelectionMark{at: time.Date(2026, 12, 9, 9, 59, 30, 0, time.UTC), platform: PlatformOpenAI},
	}
	errored := account(4, "acc-d")
	errored.Status = StatusError
	errored.ErrorMessage = "Access token revoked (401)"
	quotaPaused := AccountSchedulingDiagnosis{Blocks: []AccountSchedulingBlock{{
		Source: AccountSchedulingBlockQuotaAutoPause, Window: "5h", Threshold: 0.9, Utilization: 0.96,
	}}}
	quotaUsed := account(3, "acc-c")
	quotaUsed.Extra = map[string]any{"codex_5h_used_percent": 96.0, "codex_7d_used_percent": 41.0}
	cooling := account(5, "acc-e")
	cooling.Extra = map[string]any{modelRateLimitsKey: map[string]any{"gpt-5": map[string]any{
		"rate_limited_at":     "2026-12-09T09:59:00Z",
		"rate_limit_reset_at": "2026-12-09T10:04:05Z",
		"reason":              "upstream_502_overloaded",
		"retry_after_seconds": 305.0,
		"retry_after_source":  "body:headers.retry-after",
	}}}
	stale := account(6, "acc-f")
	members := []routingGroupMember{
		{account: account(1, "acc-a"), load: &AccountLoadInfo{AccountID: 1, CurrentConcurrency: 1, WaitingCount: 2}},
		{account: account(2, "acc-b")},
		{account: quotaUsed, scheduling: quotaPaused, quotaLimited: true},
		{account: errored},
		{account: cooling},
		{account: stale},
	}
	attachRoutingGroupSnapshot(context.Background(), d, members, PlatformComposite)
	out, _ := json.MarshalIndent(d, "", "  ")
	fmt.Println(string(out))
	// Output:
	// {
	//   "group_id": 3,
	//   "group_name": "codex-pool",
	//   "model": "gpt-5",
	//   "pool_size": 2,
	//   "candidates": [
	//     {
	//       "account_id": 1,
	//       "account_name": "acc-a",
	//       "platform": "openai",
	//       "reason": "excluded",
	//       "load_current": 0,
	//       "load_max": 0
	//     },
	//     {
	//       "account_id": 2,
	//       "account_name": "acc-b",
	//       "platform": "openai",
	//       "checks": {
	//         "platform": true,
	//         "quota": false,
	//         "schedulable": true
	//       },
	//       "reason": "model_rate_limited",
	//       "recover_at": "2026-12-09T10:00:00Z",
	//       "load_current": 0,
	//       "load_max": 0
	//     }
	//   ],
	//   "attempts": [
	//     {
	//       "attempt": 1,
	//       "account_id": 1,
	//       "account_name": "acc-a",
	//       "status_code": 429,
	//       "duration_ms": 812,
	//       "next": "switch",
	//       "error_kind": "rate_limit",
	//       "upstream_message": "Rate limit reached for gpt-5"
	//     }
	//   ],
	//   "reason": "excluded",
	//   "raw": "no available accounts (pool=2, filtered: excluded=1 model_rate_limited=1)",
	//   "summary": {
	//     "total": 6,
	//     "in_pool": 2,
	//     "eligible": 1,
	//     "tried": 1,
	//     "waiting": 2
	//   },
	//   "group_accounts": [
	//     {
	//       "account_id": 1,
	//       "account_name": "acc-a",
	//       "platform": "openai",
	//       "status": "active",
	//       "schedulable": true,
	//       "stage": "tried",
	//       "load_current": 1,
	//       "load_max": 5,
	//       "attempts": [
	//         1
	//       ],
	//       "checks": {
	//         "status_ok": true,
	//         "quota_limited": false,
	//         "quota_ok": true,
	//         "model_supported": true,
	//         "model_cooldown": false,
	//         "has_slot": true
	//       },
	//       "load_waiting": 2,
	//       "captured_at": "2026-12-09T09:59:30Z"
	//     },
	//     {
	//       "account_id": 2,
	//       "account_name": "acc-b",
	//       "platform": "openai",
	//       "status": "active",
	//       "schedulable": true,
	//       "stage": "rejected",
	//       "reason": "model_rate_limited",
	//       "recover_at": "2026-12-09T10:00:00Z",
	//       "load_current": 0,
	//       "load_max": 5,
	//       "checks": {
	//         "status_ok": true,
	//         "quota_limited": false,
	//         "quota_ok": true,
	//         "model_supported": true,
	//         "model_cooldown": true,
	//         "has_slot": true
	//       },
	//       "load_waiting": 0,
	//       "cooldown_until": "2026-12-09T10:00:00Z",
	//       "cooldown_reason": "model_rate_limited",
	//       "captured_at": "2026-12-09T09:59:30Z"
	//     },
	//     {
	//       "account_id": 3,
	//       "account_name": "acc-c",
	//       "platform": "openai",
	//       "status": "active",
	//       "schedulable": true,
	//       "stage": "not_in_pool",
	//       "reason": "quota_auto_pause_5h",
	//       "reason_detail": "5h window used 96% (threshold 90%)",
	//       "load_current": 0,
	//       "load_max": 5,
	//       "checks": {
	//         "status_ok": true,
	//         "quota_limited": true,
	//         "quota_ok": false,
	//         "model_supported": true,
	//         "model_cooldown": false,
	//         "has_slot": true
	//       },
	//       "quota_5h_used_pct": 96,
	//       "quota_7d_used_pct": 41,
	//       "load_waiting": 0,
	//       "captured_at": "2026-12-09T09:59:30Z"
	//     },
	//     {
	//       "account_id": 4,
	//       "account_name": "acc-d",
	//       "platform": "openai",
	//       "status": "error",
	//       "schedulable": true,
	//       "stage": "not_in_pool",
	//       "reason": "account_status_error",
	//       "reason_detail": "Access token revoked (401)",
	//       "load_current": 0,
	//       "load_max": 5,
	//       "checks": {
	//         "status_ok": false,
	//         "quota_limited": false,
	//         "quota_ok": true,
	//         "model_supported": true,
	//         "model_cooldown": false,
	//         "has_slot": true
	//       },
	//       "load_waiting": 0,
	//       "captured_at": "2026-12-09T09:59:30Z"
	//     },
	//     {
	//       "account_id": 5,
	//       "account_name": "acc-e",
	//       "platform": "openai",
	//       "status": "active",
	//       "schedulable": true,
	//       "stage": "not_in_pool",
	//       "reason": "model_rate_limited",
	//       "reason_detail": "upstream_502_overloaded · retry-after 305s (body:headers.retry-after)",
	//       "recover_at": "2026-12-09T10:04:05Z",
	//       "load_current": 0,
	//       "load_max": 5,
	//       "checks": {
	//         "status_ok": true,
	//         "quota_limited": false,
	//         "quota_ok": true,
	//         "model_supported": true,
	//         "model_cooldown": true,
	//         "has_slot": true
	//       },
	//       "load_waiting": 0,
	//       "cooldown_until": "2026-12-09T10:04:05Z",
	//       "cooldown_reason": "upstream_502_overloaded",
	//       "captured_at": "2026-12-09T09:59:30Z"
	//     },
	//     {
	//       "account_id": 6,
	//       "account_name": "acc-f",
	//       "platform": "openai",
	//       "status": "active",
	//       "schedulable": true,
	//       "stage": "not_in_pool",
	//       "reason": "not_in_snapshot",
	//       "reason_detail": "schedulable at selection time but absent from the scheduler pool",
	//       "load_current": 0,
	//       "load_max": 5,
	//       "checks": {
	//         "status_ok": true,
	//         "quota_limited": false,
	//         "quota_ok": true,
	//         "model_supported": true,
	//         "model_cooldown": false,
	//         "has_slot": true
	//       },
	//       "load_waiting": 0,
	//       "captured_at": "2026-12-09T09:59:30Z"
	//     }
	//   ]
	// }
}

func ExampleComputeOpsErrorAttribution() {
	upstream429 := 429
	rows := []struct {
		log *OpsErrorLog
		raw string
	}{
		{
			log: &OpsErrorLog{
				Phase:   "upstream",
				Owner:   "provider",
				Message: "Upstream request failed",
				Raw: OpsErrorRawFields{
					ClientStatusCode:     429,
					UpstreamStatusCode:   &upstream429,
					UpstreamErrorMessage: "Rate limit reached for gpt-5 on requests per min (RPM): Limit 500",
				},
			},
			raw: `{"error":{"message":"Rate limit reached for gpt-5","code":"rate_limit_exceeded"}}`,
		},
		{
			log: &OpsErrorLog{
				Phase:   "routing",
				Owner:   "platform",
				Message: "No available accounts",
				Raw:     OpsErrorRawFields{ClientStatusCode: 503, ErrorReason: "quota_auto_pause_5h"},
			},
			raw: "no available accounts (pool=3, filtered: quota_auto_pause_5h=3)",
		},
	}
	for _, row := range rows {
		out, _ := json.MarshalIndent(ComputeOpsErrorAttribution(row.log, row.raw), "", "  ")
		fmt.Println(string(out))
	}
	// Output:
	// {
	//   "category": "upstream_rate_limit",
	//   "rule": "upstream_429",
	//   "client_status": 429,
	//   "upstream_status": 429,
	//   "summary": "上游限流（upstream_429）：Rate limit reached for gpt-5 on requests per min (RPM): Limit 500",
	//   "raw_response": "{\"error\":{\"message\":\"Rate limit reached for gpt-5\",\"code\":\"rate_limit_exceeded\"}}"
	// }
	// {
	//   "category": "gateway_no_account",
	//   "rule": "quota_auto_pause_5h",
	//   "client_status": 503,
	//   "upstream_status": null,
	//   "summary": "网关选号失败（quota_auto_pause_5h）：No available accounts",
	//   "raw_response": "no available accounts (pool=3, filtered: quota_auto_pause_5h=3)"
	// }
}
