//go:build integration

package repository

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// TestGetDashboardStats_NormalAccountsMatchesSchedulerPrefilter 锁住首页「正常账号数」的口径。
//
// 这个数字曾经只看 status + schedulable，于是限流中、过载中、临时停调、已过期的账号
// 全被算成"正常"——而它恰恰是管理员每天第一眼看的数字。口径必须与调度器的 DB 预过滤
// （accountRepository.ListSchedulableByPlatforms）一致。
func (s *UsageLogRepoSuite) TestGetDashboardStats_NormalAccountsMatchesSchedulerPrefilter() {
	now := time.Now().UTC()
	future := now.Add(30 * time.Minute)
	past := now.Add(-30 * time.Minute)

	// 套件内其它用例也会建账号，绝对值不可靠，只比自己造出来的这批带来的增量。
	before, err := s.repo.GetDashboardStats(s.ctx)
	s.Require().NoError(err)

	// 唯一应当计入"正常"的账号。
	mustCreateAccount(s.T(), s.client, &service.Account{Name: "dash-healthy"})

	// 某个模型正在冷却的账号整体仍可调度（计入"正常"），同时计入"限流"。
	mustCreateAccount(s.T(), s.client, &service.Account{
		Name: "dash-model-cooling",
		Extra: map[string]any{"model_rate_limits": map[string]any{
			"gpt-5.5": map[string]any{"rate_limit_reset_at": future.UTC().Format(time.RFC3339)},
		}},
	})
	// 遗留的账号级过载列已废弃：不再排除。
	mustCreateAccount(s.T(), s.client, &service.Account{
		Name: "dash-legacy-overloaded", OverloadUntil: &future,
	})

	// 以下每一个都不可调度，全都必须被排除。
	mustCreateAccount(s.T(), s.client, &service.Account{
		Name: "dash-error", Status: service.StatusError,
	})

	// 临时停调与过期两个字段 fixture 不支持，建完直接改行。
	tempUnsched := mustCreateAccount(s.T(), s.client, &service.Account{Name: "dash-temp-unsched"})
	_, err = s.client.Account.UpdateOneID(tempUnsched.ID).
		SetTempUnschedulableUntil(future).
		SetTempUnschedulableReason("test").
		Save(s.ctx)
	s.Require().NoError(err)

	expired := mustCreateAccount(s.T(), s.client, &service.Account{Name: "dash-expired"})
	_, err = s.client.Account.UpdateOneID(expired.ID).
		SetAutoPauseOnExpired(true).
		SetExpiresAt(past).
		Save(s.ctx)
	s.Require().NoError(err)

	// 过期但没开自动暂停：仍然可调度，必须算"正常"。
	expiredNoAutoPause := mustCreateAccount(s.T(), s.client, &service.Account{Name: "dash-expired-no-autopause"})
	_, err = s.client.Account.UpdateOneID(expiredNoAutoPause.ID).
		SetAutoPauseOnExpired(false).
		SetExpiresAt(past).
		Save(s.ctx)
	s.Require().NoError(err)

	// 模型冷却已经过期：不再算限流。
	staleLimit := mustCreateAccount(s.T(), s.client, &service.Account{
		Name: "dash-model-cooling-expired",
		Extra: map[string]any{"model_rate_limits": map[string]any{
			"gpt-5.5": map[string]any{"rate_limit_reset_at": past.UTC().Format(time.RFC3339)},
		}},
	})
	s.Require().NotNil(staleLimit)

	after, err := s.repo.GetDashboardStats(s.ctx)
	s.Require().NoError(err)

	s.Require().EqualValues(8, after.TotalAccounts-before.TotalAccounts)
	// healthy + model-cooling + legacy-overloaded + expired-no-autopause + cooling-expired 仍可调度；
	// 异常 / 临时停调 / 已过期这三个必须被排除。
	s.Require().EqualValues(5, after.NormalAccounts-before.NormalAccounts)
	s.Require().EqualValues(1, after.ErrorAccounts-before.ErrorAccounts)
	s.Require().EqualValues(1, after.RateLimitAccounts-before.RateLimitAccounts)
	s.Require().EqualValues(0, after.OverloadAccounts-before.OverloadAccounts)
}
