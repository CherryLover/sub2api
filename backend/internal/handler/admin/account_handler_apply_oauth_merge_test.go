//go:build unit

package admin

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// applyOAuth 以给定已有账号调用重新授权接口，返回提交给 UpdateAccount 的 credentials。
func applyOAuth(t *testing.T, existing *service.Account, body string) map[string]any {
	t.Helper()
	gin.SetMode(gin.TestMode)
	stub := newStubAdminService()
	stub.getAccountResult = existing
	handler := NewAccountHandler(stub, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.POST("/accounts/:id/apply-oauth-credentials", handler.ApplyOAuthCredentials)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/accounts/1/apply-oauth-credentials", bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")

	router.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, 1, stub.updateAccountCalls)
	require.NotNil(t, stub.lastUpdateAccountInput)
	return stub.lastUpdateAccountInput.Credentials
}

func TestApplyOAuthCredentials_OpenAIPreservesNonSensitiveConfig(t *testing.T) {
	existing := &service.Account{
		ID:       1,
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeOAuth,
		Credentials: map[string]any{
			"access_token":                 "old-at",
			"refresh_token":                "old-rt",
			"chatgpt_account_id":           "acct-old",
			"plan_type":                    "plus",
			"model_mapping":                map[string]any{"gpt-5": "gpt-5-codex"},
			"compact_model_mapping":        map[string]any{"gpt-5": "gpt-5-mini"},
			"account_scheduling_threshold": map[string]any{"enabled": true},
			"header_override_enabled":      true,
			"header_overrides":             map[string]any{"x-a": "1"},
		},
	}
	body := `{"type":"oauth","credentials":{"access_token":"new-at","refresh_token":"new-rt",` +
		`"expires_at":"2030-01-01T00:00:00Z","chatgpt_account_id":"acct-new"}}`

	got := applyOAuth(t, existing, body)

	require.Equal(t, "new-at", got["access_token"])
	require.Equal(t, "new-rt", got["refresh_token"])
	require.Equal(t, "acct-new", got["chatgpt_account_id"])
	require.NotContains(t, got, "plan_type", "旧授权的身份键不应被继承")
	for _, key := range []string{
		"model_mapping", "compact_model_mapping", "account_scheduling_threshold",
		"header_override_enabled", "header_overrides",
	} {
		require.Equal(t, existing.Credentials[key], got[key], key)
	}
}

func TestApplyOAuthCredentials_AnthropicPreservesNonSensitiveConfig(t *testing.T) {
	existing := &service.Account{
		ID:       1,
		Platform: service.PlatformAnthropic,
		Type:     service.AccountTypeOAuth,
		Credentials: map[string]any{
			"access_token":              "old-at",
			"org_uuid":                  "org-old",
			"model_mapping":             map[string]any{"claude-x": "claude-y"},
			"intercept_warmup_requests": true,
		},
	}
	body := `{"type":"oauth","credentials":{"access_token":"new-at","refresh_token":"new-rt","org_uuid":"org-new"}}`

	got := applyOAuth(t, existing, body)

	require.Equal(t, "new-at", got["access_token"])
	require.Equal(t, "new-rt", got["refresh_token"])
	require.Equal(t, "org-new", got["org_uuid"])
	require.Equal(t, existing.Credentials["model_mapping"], got["model_mapping"])
	require.Equal(t, true, got["intercept_warmup_requests"])
}
