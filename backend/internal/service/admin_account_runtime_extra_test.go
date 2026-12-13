//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// ============================================================================
//  编辑保存不得用前端旧快照覆盖 extra 中的后端运行时状态
// ============================================================================

type runtimeExtraRepoStub struct {
	mockAccountRepoForGemini
	account *Account
}

func (r *runtimeExtraRepoStub) GetByID(ctx context.Context, id int64) (*Account, error) {
	return r.account, nil
}

func (r *runtimeExtraRepoStub) Update(ctx context.Context, account *Account) error {
	r.account = account
	return nil
}

// updateAccountExtra 以 dbExtra 为数据库现状，提交 requested 后返回落库的 extra。
func updateAccountExtra(t *testing.T, dbExtra, requested map[string]any) map[string]any {
	t.Helper()
	repo := &runtimeExtraRepoStub{account: &Account{
		ID:       7,
		Platform: PlatformAnthropic,
		Type:     AccountTypeAPIKey,
		Status:   StatusActive,
		Extra:    dbExtra,
	}}
	svc := &adminServiceImpl{accountRepo: repo}
	_, err := svc.UpdateAccount(context.Background(), 7, &UpdateAccountInput{Extra: requested})
	require.NoError(t, err)
	return repo.account.Extra
}

func freshCooldown() map[string]any {
	return map[string]any{"claude-sonnet-4-5": map[string]any{"rate_limit_reset_at": "2099-01-01T00:00:00Z"}}
}

func staleCooldown() map[string]any {
	return map[string]any{"claude-opus-4": map[string]any{"rate_limit_reset_at": "2000-01-01T00:00:00Z"}}
}

func TestUpdateAccount_StaleRuntimeExtraDoesNotOverwriteDB(t *testing.T) {
	db := map[string]any{
		modelRateLimitsKey:      freshCooldown(),
		modelThrottleLastKey:    map[string]any{"m": "new"},
		lastCooldownEventKey:    map[string]any{"scope": "new"},
		"grok_sched_reset_at":   "2099-01-01T00:00:00Z",
		"codex_5h_used_percent": 80.0,
		"kimi_balance_low":      true,
		"base_rpm":              10,
	}
	requested := map[string]any{
		modelRateLimitsKey:      staleCooldown(),
		modelThrottleLastKey:    map[string]any{"m": "old"},
		lastCooldownEventKey:    map[string]any{"scope": "old"},
		"grok_sched_reset_at":   "2000-01-01T00:00:00Z",
		"codex_5h_used_percent": 10.0,
		"kimi_balance_low":      false,
		"base_rpm":              20,
	}

	got := updateAccountExtra(t, db, requested)

	require.Equal(t, freshCooldown(), got[modelRateLimitsKey])
	require.Equal(t, map[string]any{"m": "new"}, got[modelThrottleLastKey])
	require.Equal(t, map[string]any{"scope": "new"}, got[lastCooldownEventKey])
	require.Equal(t, "2099-01-01T00:00:00Z", got["grok_sched_reset_at"])
	require.Equal(t, 80.0, got["codex_5h_used_percent"])
	require.Equal(t, true, got["kimi_balance_low"])
	require.Equal(t, 20, got["base_rpm"], "管理员配置键应照常更新")
}

func TestUpdateAccount_MissingRuntimeExtraIsKept(t *testing.T) {
	db := map[string]any{
		modelRateLimitsKey:           freshCooldown(),
		"passive_usage_sampled_at":   "2026-12-01T00:00:00Z",
		"openai_responses_supported": true,
		"base_rpm":                   10,
		"window_cost_limit":          5,
	}
	requested := map[string]any{"base_rpm": 30}

	got := updateAccountExtra(t, db, requested)

	require.Equal(t, freshCooldown(), got[modelRateLimitsKey])
	require.Equal(t, "2026-12-01T00:00:00Z", got["passive_usage_sampled_at"])
	require.Equal(t, true, got["openai_responses_supported"])
	require.Equal(t, 30, got["base_rpm"])
	_, hasWindowCost := got["window_cost_limit"]
	require.False(t, hasWindowCost, "配置键缺省即删除的语义保持不变")
}

func TestUpdateAccount_RuntimeExtraAbsentInDBIsNotWritten(t *testing.T) {
	requested := map[string]any{
		modelRateLimitsKey:    staleCooldown(),
		lastCooldownEventKey:  map[string]any{"scope": "old"},
		"grok_usage_snapshot": map[string]any{"x": 1},
		"base_rpm":            10,
	}

	got := updateAccountExtra(t, map[string]any{}, requested)

	for _, key := range []string{modelRateLimitsKey, lastCooldownEventKey, "grok_usage_snapshot"} {
		_, exists := got[key]
		require.False(t, exists, "运行时键 %s 不应由编辑保存写入", key)
	}
	require.Equal(t, 10, got["base_rpm"])
}

func TestUpdateAccount_QuotaUsageExtraKeepsLegacySemantics(t *testing.T) {
	db := map[string]any{
		"quota_limit": 100.0,
		"quota_used":  42.0,
	}
	requested := map[string]any{
		"quota_limit":      200.0,
		"quota_used":       1.0,
		"quota_daily_used": 3.0,
	}

	got := updateAccountExtra(t, db, requested)

	require.Equal(t, 200.0, got["quota_limit"], "配额上限是管理员配置")
	require.Equal(t, 42.0, got["quota_used"], "数据库已有用量时以数据库为准")
	require.Equal(t, 3.0, got["quota_daily_used"], "数据库没有时沿用请求值（历史语义）")
}

func TestRuntimeExtraKeys_ExcludeAdminConfigKeys(t *testing.T) {
	set := make(map[string]struct{}, len(runtimeExtraKeys))
	for _, key := range runtimeExtraKeys {
		set[key] = struct{}{}
	}
	for _, key := range []string{
		"base_rpm", "quota_limit", "codex_credits_mode", "codex_fingerprint_mode",
		"openai_responses_mode", "openai_compact_mode", "privacy_mode", "allow_overages",
		"drive_storage_limit", "drive_storage_usage", "drive_tier_updated_at",
	} {
		_, exists := set[key]
		require.False(t, exists, "%s 不能被当作运行时键", key)
	}
	require.Contains(t, runtimeExtraKeys, "deepseek_balance_updated_at")
	require.Contains(t, runtimeExtraKeys, "zhipu_5h_used_percent")
}
