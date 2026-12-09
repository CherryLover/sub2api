//go:build unit

package service

import (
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
	}
	errored := account(4, "acc-d")
	errored.Status = StatusError
	errored.ErrorMessage = "Access token revoked (401)"
	quotaPaused := AccountSchedulingDiagnosis{Blocks: []AccountSchedulingBlock{{
		Source: AccountSchedulingBlockQuotaAutoPause, Window: "5h", Threshold: 0.9, Utilization: 0.96,
	}}}
	members := []routingGroupMember{
		{account: account(1, "acc-a"), load: &AccountLoadInfo{AccountID: 1, CurrentConcurrency: 1}},
		{account: account(2, "acc-b")},
		{account: account(3, "acc-c"), scheduling: quotaPaused},
		{account: errored},
	}
	attachRoutingGroupSnapshot(d, members, PlatformOpenAI)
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
	//     "total": 4,
	//     "in_pool": 2,
	//     "eligible": 1,
	//     "tried": 1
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
	//       ]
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
	//       "load_max": 5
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
	//       "load_max": 5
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
	//       "load_max": 5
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
