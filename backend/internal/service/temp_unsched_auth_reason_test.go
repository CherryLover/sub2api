//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestIsAuthTempUnschedReason(t *testing.T) {
	thresholdReason := BuildDetailedAccountSchedulingThresholdReason(AccountSchedulingThresholdReasonInput{
		Platform: PlatformOpenAI, Window: "7d", ThresholdPercent: 95, UsedPercent: 97,
		Until: time.Now().Add(time.Hour), Now: time.Now(),
	})
	cases := []struct {
		reason string
		auth   bool
	}{
		{"OAuth 401: invalid_token", true},
		{"OAuth 401 (no refresh_token): expired", true},
		{"Authentication failed (401): invalid or expired credentials", true},
		{"token refresh retry exhausted: network timeout", true},
		{"token refresh failed on request path: boom", true},
		{string(GrokCredentialReasonRevoked), true},
		{`{"status_code":401,"rule_index":0,"error_message":"unauthorized"}`, true},
		{`{"status_code":429,"rule_index":0,"error_message":"rate limited"}`, false},
		{`{"status_code":0,"matched_keyword":"stream_timeout","rule_index":-1}`, false},
		{"OpenAI 403 temporary cooldown (1/3): Access forbidden (403): suspended", false},
		{string(GrokCredentialReasonProviderDown), false},
		{thresholdReason, false},
		{"", false},
	}
	for _, tc := range cases {
		require.Equalf(t, tc.auth, isAuthTempUnschedReason(tc.reason), "reason=%q", tc.reason)
	}
}

// 刷新成功只证明凭据恢复：限流 / 超时等非凭据停调必须原样保留（DB 与 Redis 都不动）。
func TestTokenRefreshService_RefreshWithRetry_KeepsNonAuthTempUnschedulable(t *testing.T) {
	repo := &tokenRefreshAccountRepo{}
	tempCache := &tempUnschedCacheStub{}
	cfg := &config.Config{TokenRefresh: config.TokenRefreshConfig{MaxRetries: 1}}
	svc := NewTokenRefreshService(repo, nil, nil, nil, nil, &tokenCacheInvalidatorStub{}, nil, cfg, tempCache)
	until := time.Now().Add(10 * time.Minute)
	account := &Account{
		ID:                      16,
		Platform:                PlatformGemini,
		Type:                    AccountTypeOAuth,
		TempUnschedulableUntil:  &until,
		TempUnschedulableReason: `{"status_code":429,"rule_index":0,"error_message":"rate limited"}`,
	}
	refresher := &tokenRefresherStub{credentials: map[string]any{"access_token": "new-token"}}

	err := svc.refreshWithRetry(context.Background(), account, refresher, refresher, time.Hour)

	require.NoError(t, err)
	require.Equal(t, 1, repo.updateCalls)
	require.Zero(t, repo.clearTempCalls, "non-auth pause must survive a successful refresh")
	require.Zero(t, tempCache.deleteCalls)
}
