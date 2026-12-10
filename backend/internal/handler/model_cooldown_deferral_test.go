package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// ============================================================================
// 延迟冷却的账号语义：成功只丢弃成功账号自己的冷却；成败不看 HTTP 状态
// ============================================================================

var overloadBodyForDeferralTest = []byte(`{"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded.","headers":{"retry-after":"305"}}}`)

func newDeferralTestContext(t *testing.T) (*gin.Context, *httptest.ResponseRecorder, func(), *service.RateLimitService, *overloadCooldownRepoStub) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	finish := beginModelCooldownDeferral(c)
	repo := &overloadCooldownRepoStub{openAIWSFailoverHandlerAccountRepoStub: openAIWSFailoverHandlerAccountRepoStub{accounts: []service.Account{
		{ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey},
		{ID: 2, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey},
	}}}
	return c, rec, finish, service.NewRateLimitService(repo, nil, &config.Config{}, nil, nil), repo
}

func applyOverloadForDeferralTest(c *gin.Context, svc *service.RateLimitService, account *service.Account) {
	svc.ApplyModelCooldown(c.Request.Context(), account, "gpt-5.2", service.UpstreamThrottle{StatusCode: http.StatusBadGateway, Body: overloadBodyForDeferralTest})
}

// 账号 1 过载（冷却延迟），"同账号重试"被调度到账号 2 并成功：账号 1 的冷却必须落库，不能被丢弃。
func TestModelCooldownDeferral_SuccessOnAnotherAccountFlushesFailedAccount(t *testing.T) {
	c, _, finish, svc, repo := newDeferralTestContext(t)
	a1 := &service.Account{ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey}

	applyOverloadForDeferralTest(c, svc, a1)
	recordModelCooldownAttempt(c, 1, errors.New("overloaded"))
	require.Empty(t, repo.recorded(), "same-account retry pending: not cooled yet")

	recordModelCooldownAttempt(c, 2, nil)
	finish()

	got := repo.recorded()
	require.Len(t, got, 1)
	require.Equal(t, "gpt-5.2", got[0].Scope)
	require.Equal(t, 5, got[0].CooldownSeconds)
}

// 账号 1 过载后同账号重试成功：账号已恢复，冷却丢弃。
func TestModelCooldownDeferral_SuccessOnSameAccountDiscards(t *testing.T) {
	c, _, finish, svc, repo := newDeferralTestContext(t)
	a1 := &service.Account{ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey}

	applyOverloadForDeferralTest(c, svc, a1)
	recordModelCooldownAttempt(c, 1, errors.New("overloaded"))
	recordModelCooldownAttempt(c, 1, nil)
	finish()

	require.Empty(t, repo.recorded())
}

// 流已开始（SSE keepalive 写出了 200）后失败、handler 不再换号直接返回：
// 不能因为 HTTP 状态是 200 就当成功丢弃冷却。
func TestModelCooldownDeferral_StreamFailureAfterOutputStillCools(t *testing.T) {
	c, rec, finish, svc, repo := newDeferralTestContext(t)
	a1 := &service.Account{ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey}

	c.Writer.WriteHeader(http.StatusOK)
	_, _ = c.Writer.WriteString(": keepalive\n\n")
	applyOverloadForDeferralTest(c, svc, a1)
	recordModelCooldownAttempt(c, 1, errors.New("stream failed after output"))
	finish()

	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, repo.recorded(), 1, "a failed request must not discard the pending cooldown")
}

// 新账号的冷却进箱时，已离开的旧账号的待写冷却先落库。
func TestModelCooldownDeferral_DeferringAnotherAccountFlushesPrevious(t *testing.T) {
	c, _, finish, svc, repo := newDeferralTestContext(t)
	a1 := &service.Account{ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey}
	a2 := &service.Account{ID: 2, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey}

	applyOverloadForDeferralTest(c, svc, a1)
	applyOverloadForDeferralTest(c, svc, a2)
	require.Len(t, repo.recorded(), 1, "account 1 was left behind → cooled")

	recordModelCooldownAttempt(c, 2, nil)
	finish()
	require.Len(t, repo.recorded(), 1, "account 2 recovered → discarded")
}
