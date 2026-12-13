//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// 重新授权：用户配置保留，token 更新。
func TestMergeReauthCredentials_PreservesConfigAndUpdatesTokens(t *testing.T) {
	existing := map[string]any{
		"access_token":                 "old-at",
		"refresh_token":                "old-rt",
		"model_mapping":                map[string]any{"gpt-5": "gpt-5-codex"},
		"compact_model_mapping":        map[string]any{"gpt-5": "gpt-5-mini"},
		"account_scheduling_threshold": 0.8,
		credKeyHeaderOverrides:         map[string]any{"x-a": "1"},
		credKeyHeaderOverrideEnabled:   true,
	}
	incoming := map[string]any{"access_token": "new-at", "refresh_token": "new-rt"}

	got := MergeReauthCredentials(existing, incoming)

	require.Equal(t, "new-at", got["access_token"])
	require.Equal(t, "new-rt", got["refresh_token"])
	require.Equal(t, existing["model_mapping"], got["model_mapping"])
	require.Equal(t, existing["compact_model_mapping"], got["compact_model_mapping"])
	require.Equal(t, 0.8, got["account_scheduling_threshold"])
	require.Equal(t, existing[credKeyHeaderOverrides], got[credKeyHeaderOverrides])
	require.Equal(t, true, got[credKeyHeaderOverrideEnabled])
	// 不修改入参
	require.Equal(t, "old-at", existing["access_token"])
	require.Len(t, incoming, 2)
}

// 授权身份键不得从旧授权继承（换号 / PAT → OAuth）。
func TestMergeReauthCredentials_DropsStaleGrantIdentity(t *testing.T) {
	existing := map[string]any{
		"access_token":       "old-at",
		"chatgpt_account_id": "acct-old",
		"organization_id":    "org-old",
		"plan_type":          "plus",
		"auth_mode":          OpenAIAuthModePersonalAccessToken,
		"openai_auth_mode":   "personal_access_token",
		"project_id":         "proj-old",
		"model_mapping":      map[string]any{"a": "b"},
	}
	incoming := map[string]any{"access_token": "new-at", "chatgpt_account_id": "acct-new"}

	got := MergeReauthCredentials(existing, incoming)

	require.Equal(t, "acct-new", got["chatgpt_account_id"])
	for _, key := range []string{"organization_id", "plan_type", "auth_mode", "openai_auth_mode", "project_id"} {
		require.NotContains(t, got, key)
	}
	require.Equal(t, existing["model_mapping"], got["model_mapping"])
}

// 与 UpdateAccount 的敏感键合并叠加：新授权没给 refresh_token 时保留旧值（既有语义不变）。
func TestMergeReauthCredentials_WithUpdateMergeKeepsRefreshTokenWhenAbsent(t *testing.T) {
	existing := map[string]any{"access_token": "old-at", "refresh_token": "old-rt", "model_mapping": map[string]any{"a": "b"}}
	incoming := map[string]any{"access_token": "new-at"}

	got := MergePreservingSensitiveCreds(existing, MergeReauthCredentials(existing, incoming))

	require.Equal(t, "new-at", got["access_token"])
	require.Equal(t, "old-rt", got["refresh_token"])
	require.Equal(t, existing["model_mapping"], got["model_mapping"])
}

func TestMergeReauthCredentials_NilSafe(t *testing.T) {
	require.Equal(t, map[string]any{"a": 1}, MergeReauthCredentials(nil, map[string]any{"a": 1}))
	require.Equal(t, map[string]any{"m": 1}, MergeReauthCredentials(map[string]any{"m": 1}, nil))
}
