//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

// modelErrorRepoStub 实现可选的 OpsModelErrorSummaryReader 能力，并记下收到的筛选条件。
type modelErrorRepoStub struct {
	OpsRepository
	rows   *OpsModelErrorRows
	err    error
	filter *OpsModelErrorSummaryFilter
}

func (s *modelErrorRepoStub) GetModelErrorRows(_ context.Context, f *OpsModelErrorSummaryFilter) (*OpsModelErrorRows, error) {
	snapshot := *f
	s.filter = &snapshot
	return s.rows, s.err
}

// modelErrorAccountRepoStub 只实现 GetByIDs，其余方法调用即 panic（嵌入的 nil 接口）。
type modelErrorAccountRepoStub struct {
	AccountRepository
	accounts []*Account
	err      error
	ids      []int64
}

func (s *modelErrorAccountRepoStub) GetByIDs(_ context.Context, ids []int64) ([]*Account, error) {
	s.ids = append([]int64(nil), ids...)
	return s.accounts, s.err
}

func cooldownExtra(model string, resetAt time.Time) map[string]any {
	return map[string]any{
		modelRateLimitsKey: map[string]any{
			model: map[string]any{"rate_limit_reset_at": resetAt.UTC().Format(time.RFC3339)},
		},
	}
}

func modelErrorFixture(now time.Time) *OpsModelErrorRows {
	at := func(minAgo int) time.Time { return now.Add(-time.Duration(minAgo) * time.Minute) }
	return &OpsModelErrorRows{
		Statuses: []OpsModelErrorStatusRow{
			{Model: "gpt-5", AccountID: 7, StatusCode: 429, Count: 9, LastAt: at(5)},
			{Model: "gpt-5", AccountID: 7, StatusCode: 502, Count: 2, LastAt: at(1)},
			{Model: "gpt-5", AccountID: 8, StatusCode: 400, Count: 3, LastAt: at(30)},
			{Model: "gpt-5", AccountID: 8, StatusCode: 529, Count: 1, LastAt: at(40)},
			{Model: "claude-x", AccountID: 7, StatusCode: 500, Count: 20, LastAt: at(2)},
			{Model: "gpt-5", AccountID: 99, StatusCode: 503, Count: 1, LastAt: at(50)},
		},
		Lasts: []OpsModelErrorLastRow{
			{Model: "gpt-5", AccountID: 7, At: at(1), Message: "  upstream\n overloaded  "},
			{Model: "gpt-5", AccountID: 8, At: at(30), Message: "Authorization: Bearer sk-secret-token " + strings.Repeat("x", 400)},
			{Model: "ghost", AccountID: 1, At: at(1), Message: "row landed between statements"},
		},
		NoAccount: []OpsModelNoAccountRow{
			{Model: "gpt-5", Count: 4, LastAt: at(0)},
			{Model: "only-routing", Count: 6, LastAt: at(10)},
		},
	}
}

func TestOpsModelErrorSummary_AggregatesByModelWithAccountsAndCooldown(t *testing.T) {
	now := time.Now().UTC()
	repo := &modelErrorRepoStub{rows: modelErrorFixture(now)}
	accounts := &modelErrorAccountRepoStub{accounts: []*Account{
		{ID: 7, Name: "codex-01", Platform: PlatformOpenAI, Extra: cooldownExtra("gpt-5", now.Add(90*time.Second))},
		{ID: 8, Name: "codex-02", Platform: PlatformOpenAI, Extra: cooldownExtra("gpt-5", now.Add(-time.Minute))},
	}}
	svc := NewOpsService(repo, nil, nil, accounts, nil, nil, nil, nil, nil, nil, nil)

	got, err := svc.GetModelErrorSummary(context.Background(), OpsModelErrorSummaryFilter{Platform: "openai"})
	require.NoError(t, err)
	require.Equal(t, "openai", repo.filter.Platform)
	require.ElementsMatch(t, []int64{7, 8, 99}, accounts.ids)

	// 错误总数倒序；只有「无可用账号」的模型也要出现，total=0 排在后面
	require.Equal(t, []string{"claude-x", "gpt-5", "only-routing"}, modelNames(got.Models))

	gpt := got.Models[1]
	require.EqualValues(t, 16, gpt.Total)
	require.Equal(t, 3, gpt.AccountCount)
	require.EqualValues(t, 9, gpt.Count429)
	require.EqualValues(t, 4, gpt.Count5xx, "502 + 529 + 503")
	require.EqualValues(t, 3, gpt.CountOther)
	require.EqualValues(t, 4, gpt.NoAccountCount)
	require.True(t, gpt.LastAt.Equal(now), "model last_at includes no-account rows")

	acc7 := gpt.Accounts[0]
	require.Equal(t, int64(7), acc7.AccountID)
	require.Equal(t, "codex-01", acc7.AccountName)
	require.Equal(t, PlatformOpenAI, acc7.Platform)
	require.Equal(t, map[int]int64{429: 9, 502: 2}, acc7.StatusCounts)
	require.EqualValues(t, 11, acc7.Total)
	require.True(t, acc7.LastAt.Equal(now.Add(-time.Minute)))
	require.Equal(t, "upstream overloaded", acc7.LastMessage)
	require.True(t, acc7.CoolingDown)
	require.NotNil(t, acc7.CooldownUntil)

	acc8 := gpt.Accounts[1]
	require.False(t, acc8.CoolingDown, "expired cooldown is not active")
	require.Nil(t, acc8.CooldownUntil)
	require.NotContains(t, acc8.LastMessage, "sk-secret-token")
	require.Equal(t, opsModelErrorMessageMaxRunes, utf8.RuneCountInString(acc8.LastMessage))

	deleted := gpt.Accounts[2]
	require.Equal(t, int64(99), deleted.AccountID)
	require.Empty(t, deleted.AccountName, "deleted account keeps empty name")

	// 冷却按模型匹配：账号 7 冷却的是 gpt-5，claude-x 行不应显示冷却
	require.False(t, got.Models[0].Accounts[0].CoolingDown)
	routingOnly := got.Models[2]
	require.Zero(t, routingOnly.Total)
	require.Empty(t, routingOnly.Accounts)
	require.NotNil(t, routingOnly.Accounts, "accounts serializes as [] not null")
}

func TestOpsModelErrorSummary_TimeRangeDefaultsAndClamp(t *testing.T) {
	repo := &modelErrorRepoStub{rows: &OpsModelErrorRows{}}
	svc := NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	got, err := svc.GetModelErrorSummary(context.Background(), OpsModelErrorSummaryFilter{})
	require.NoError(t, err)
	require.Equal(t, 24*time.Hour, repo.filter.Until.Sub(repo.filter.Since))
	require.NotNil(t, got.Models)
	require.Empty(t, got.Models)

	until := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	_, err = svc.GetModelErrorSummary(context.Background(), OpsModelErrorSummaryFilter{Since: until.Add(-10 * 24 * time.Hour), Until: until})
	require.NoError(t, err)
	require.True(t, repo.filter.Until.Equal(until))
	require.Equal(t, 7*24*time.Hour, repo.filter.Until.Sub(repo.filter.Since), "range is clamped to 7d")

	badGroup := int64(0)
	_, err = svc.GetModelErrorSummary(context.Background(), OpsModelErrorSummaryFilter{GroupID: &badGroup})
	require.NoError(t, err)
	require.Nil(t, repo.filter.GroupID)
}

func TestOpsModelErrorSummary_Errors(t *testing.T) {
	until := time.Now().UTC().Add(-time.Hour)
	svc := NewOpsService(&modelErrorRepoStub{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	_, err := svc.GetModelErrorSummary(context.Background(), OpsModelErrorSummaryFilter{Since: until, Until: until})
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))

	noCapability := NewOpsService(struct{ OpsRepository }{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	_, err = noCapability.GetModelErrorSummary(context.Background(), OpsModelErrorSummaryFilter{})
	require.Equal(t, http.StatusServiceUnavailable, infraerrors.Code(err))

	boom := errors.New("db down")
	failing := NewOpsService(&modelErrorRepoStub{err: boom}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	_, err = failing.GetModelErrorSummary(context.Background(), OpsModelErrorSummaryFilter{})
	require.ErrorIs(t, err, boom)
}

// 取账号失败只降级：计数照常返回，只缺账号名与冷却。
func TestOpsModelErrorSummary_AccountLookupFailureDegrades(t *testing.T) {
	now := time.Now().UTC()
	repo := &modelErrorRepoStub{rows: modelErrorFixture(now)}
	accounts := &modelErrorAccountRepoStub{err: errors.New("accounts down")}
	svc := NewOpsService(repo, nil, nil, accounts, nil, nil, nil, nil, nil, nil, nil)

	got, err := svc.GetModelErrorSummary(context.Background(), OpsModelErrorSummaryFilter{})
	require.NoError(t, err)
	require.Len(t, got.Models, 3)
	require.Empty(t, got.Models[1].Accounts[0].AccountName)
	require.EqualValues(t, 16, got.Models[1].Total)
}

func modelNames(items []*OpsModelErrorItem) []string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item.Model)
	}
	return names
}
