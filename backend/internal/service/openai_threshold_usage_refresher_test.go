//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type thresholdRefreshRepoStub struct {
	rateLimitAccountRepoStub
	accounts []Account
}

func (r *thresholdRefreshRepoStub) ListByPlatform(_ context.Context, platform string) ([]Account, error) {
	out := make([]Account, 0, len(r.accounts))
	for _, account := range r.accounts {
		if account.Platform == platform {
			out = append(out, account)
		}
	}
	return out, nil
}

type thresholdRefreshProberStub struct {
	ids []int64
	err error
}

func (p *thresholdRefreshProberStub) refreshOpenAICodexSnapshot(_ context.Context, account *Account) (bool, error) {
	p.ids = append(p.ids, account.ID)
	return p.err == nil, p.err
}

func thresholdRefreshOAuthAccount(id int64, usedPercent float64) Account {
	account := *openAIThresholdTestAccount(id, usedPercent, time.Now().Add(48*time.Hour))
	account.Type = AccountTypeOAuth
	return account
}

// 只刷新"可调度、OpenAI OAuth、非影子、且正被阈值实时排除"的账号。
func TestOpenAIThresholdUsageRefresher_SelectsOnlyThresholdExcludedOAuthAccounts(t *testing.T) {
	rl, _ := newThresholdTestRateLimiter(t, `{"openai":90}`)

	underThreshold := thresholdRefreshOAuthAccount(2, 40)
	apiKey := thresholdRefreshOAuthAccount(3, 97)
	apiKey.Type = AccountTypeAPIKey
	manuallyPaused := thresholdRefreshOAuthAccount(4, 97)
	manuallyPaused.Schedulable = false
	authPaused := thresholdRefreshOAuthAccount(5, 97)
	authUntil := time.Now().Add(10 * time.Minute)
	authPaused.TempUnschedulableUntil = &authUntil
	authPaused.TempUnschedulableReason = "OAuth 401: invalid_token"
	shadow := thresholdRefreshOAuthAccount(6, 97)
	parentID := int64(1)
	shadow.ParentAccountID = &parentID
	anthropic := thresholdRefreshOAuthAccount(7, 97)
	anthropic.Platform = PlatformAnthropic

	repo := &thresholdRefreshRepoStub{accounts: []Account{
		thresholdRefreshOAuthAccount(1, 97),
		underThreshold, apiKey, manuallyPaused, authPaused, shadow, anthropic,
		thresholdRefreshOAuthAccount(8, 92),
	}}
	prober := &thresholdRefreshProberStub{}
	refresher := NewOpenAIThresholdUsageRefresher(repo, rl, nil, time.Minute)
	refresher.prober = prober

	refresher.runOnce(context.Background())

	require.Equal(t, []int64{1, 8}, prober.ids)
}

// 单个账号探测失败不影响同轮其它账号。
func TestOpenAIThresholdUsageRefresher_ContinuesAfterProbeFailure(t *testing.T) {
	rl, _ := newThresholdTestRateLimiter(t, `{"openai":90}`)
	repo := &thresholdRefreshRepoStub{accounts: []Account{
		thresholdRefreshOAuthAccount(11, 97),
		thresholdRefreshOAuthAccount(12, 99),
	}}
	prober := &thresholdRefreshProberStub{err: errors.New("probe failed")}
	refresher := NewOpenAIThresholdUsageRefresher(repo, rl, nil, time.Minute)
	refresher.prober = prober

	refresher.runOnce(context.Background())

	require.Equal(t, []int64{11, 12}, prober.ids)
}

// interval <= 0 即关闭：Start 不起协程，Stop 立即返回。
func TestOpenAIThresholdUsageRefresher_DisabledWhenIntervalNotPositive(t *testing.T) {
	rl, _ := newThresholdTestRateLimiter(t, `{"openai":90}`)
	refresher := NewOpenAIThresholdUsageRefresher(&thresholdRefreshRepoStub{}, rl, nil, 0)
	refresher.prober = &thresholdRefreshProberStub{}

	refresher.Start()
	refresher.Stop()
}
