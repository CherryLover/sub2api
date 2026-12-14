package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSupportsUpstreamModelSync(t *testing.T) {
	t.Parallel()

	codeAssist := map[string]any{"project_id": "code-assist-project"}
	cases := []struct {
		name        string
		account     *Account
		wantSupport bool
	}{
		{"nil account", nil, false},
		{"gemini apikey", &Account{Platform: PlatformGemini, Type: AccountTypeAPIKey}, true},
		{"gemini oauth ai studio", &Account{Platform: PlatformGemini, Type: AccountTypeOAuth}, true},
		{"gemini oauth code assist", &Account{Platform: PlatformGemini, Type: AccountTypeOAuth, Credentials: codeAssist}, false},
		{"gemini service account", &Account{Platform: PlatformGemini, Type: AccountTypeServiceAccount}, true},
		{"gemini upstream", &Account{Platform: PlatformGemini, Type: AccountTypeUpstream}, false},
		{"anthropic apikey", &Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey}, true},
		{"anthropic setup token", &Account{Platform: PlatformAnthropic, Type: AccountTypeSetupToken}, true},
		{"anthropic bedrock", &Account{Platform: PlatformAnthropic, Type: AccountTypeBedrock}, false},
		{"anthropic service account", &Account{Platform: PlatformAnthropic, Type: AccountTypeServiceAccount}, false},
		{"openai oauth", &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}, true},
		{"openai setup token", &Account{Platform: PlatformOpenAI, Type: AccountTypeSetupToken}, false},
		{"grok oauth", &Account{Platform: PlatformGrok, Type: AccountTypeOAuth}, true},
		{"deepseek apikey", &Account{Platform: PlatformDeepseek, Type: AccountTypeAPIKey}, true},
		{"kimi oauth", &Account{Platform: PlatformKimi, Type: AccountTypeOAuth}, false},
		{"antigravity upstream", &Account{Platform: PlatformAntigravity, Type: AccountTypeUpstream}, true},
		{"unknown platform", &Account{Platform: "unknown", Type: AccountTypeAPIKey}, false},
	}
	for _, tc := range cases {
		require.Equal(t, tc.wantSupport, SupportsUpstreamModelSync(tc.account), tc.name)
	}
}

func TestFetchUpstreamSupportedModelsRejectsUnsupportedGeminiTypes(t *testing.T) {
	t.Parallel()

	svc := &AccountTestService{httpUpstream: &httpUpstreamRecorder{}, cfg: upstreamModelSyncTestConfig()}
	accounts := []*Account{
		{Platform: PlatformGemini, Type: AccountTypeUpstream},
		{Platform: PlatformGemini, Type: AccountTypeOAuth, Credentials: map[string]any{"project_id": "p"}},
	}
	for _, account := range accounts {
		_, err := svc.FetchUpstreamSupportedModels(context.Background(), account)

		var syncErr *UpstreamModelSyncError
		require.True(t, errors.As(err, &syncErr), account.Type)
		require.Equal(t, UpstreamModelSyncErrorUnsupported, syncErr.Kind)
		require.Contains(t, syncErr.SafeMessage(), "not supported")
	}
}
