package service

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ============================================================================
// 递增模型冷却：连续失败翻倍、一次成功清零
// ----------------------------------------------------------------------------
// 适用于"多半瞬时、偶尔持续"的上游故障（普通 5xx、空上游等）：
//
//	第 n 次连续失败  冷却 = Base·2^(n-1)，封顶 Max     （5s→10s→20s→40s→80s→120s）
//	一次成功        该 (账号, 模型) 计数清零
//	TTL 内无新失败  计数自动作废，下次从 Base 起步
//
// 翻倍不合适时可给显式阶梯 Steps（第 n 次取 Steps[n-1]，末项封顶），如 Grok 未分类 403
// 的 2m→5m→30m。每类策略持有独立计数器与 TTL，互不串号。
//
// 计数是进程内的（多实例各自学习）；冷却本身走 writeAccountModelCooldown，
// 与 429 / 过载共用 model_rate_limits + model_throttle_last——调度器与管理端
// "限流情况"无需新代码即可看到。上游等待（Retry-After 等）只记录不采用：
// 5xx 的等待线上不可信（见 model_cooldown_policy.go），冷却时长只由递增序列决定。
// ============================================================================

const (
	modelFailureStreakTTL        = 10 * time.Minute
	modelFailureStreakMaxEntries = 4096
)

// grokForbiddenStreakTTL 必须大于阶梯封顶 30m：30m 冷却到期后再来的 403 要接着计数，
// 否则计数先过期、阶梯在 2m→5m→30m→2m 间循环，永远停不到封顶。取 2h = 封顶 + 充足余量；
// 账号安静两小时后自然从 2m 重新起步。
const grokForbiddenStreakTTL = 2 * time.Hour

// modelBackoffPolicy 描述一类递增冷却：翻倍（Base/Max）或显式阶梯（Steps），加它独立的连续失败计数。
type modelBackoffPolicy struct {
	Base    time.Duration
	Max     time.Duration
	Steps   []time.Duration // 非空时按阶梯取值，忽略 Base/Max
	Streaks *modelFailureStreaks
}

// grokServerErrorBackoff：Grok 普通 5xx 与空上游（合成 502 / 空输出）共用的 (账号, 模型) 递增冷却。
// 两者同属"上游对该模型不健康"，交替出现时应持续升级而非各自从 5s 起步。
var grokServerErrorBackoff = modelBackoffPolicy{
	Base:    5 * time.Second,
	Max:     120 * time.Second,
	Streaks: newModelFailureStreaks(modelFailureStreakTTL),
}

// grokForbiddenBackoff：Grok 未分类 403 的递增冷却，2m→5m→30m 封顶。
// 403 多指向账号 / 权限而非上游健康，与 5xx 性质不同，故计数独立、不与 grokServerErrorBackoff 共用。
var grokForbiddenBackoff = modelBackoffPolicy{
	Steps:   []time.Duration{2 * time.Minute, 5 * time.Minute, 30 * time.Minute},
	Streaks: newModelFailureStreaks(grokForbiddenStreakTTL),
}

// escalatingCooldown 返回第 streak 次连续失败的冷却：base 翻倍 streak-1 次，封顶 ceiling。
func escalatingCooldown(streak int, base, ceiling time.Duration) time.Duration {
	wait := base
	for i := 1; i < streak && wait < ceiling; i++ {
		wait *= 2
	}
	if wait > ceiling {
		return ceiling
	}
	return wait
}

// steppedCooldown 返回第 streak 次连续失败的阶梯冷却：超出阶梯长度取末项（封顶）。
func steppedCooldown(streak int, steps []time.Duration) time.Duration {
	return steps[min(max(streak, 1), len(steps))-1]
}

// Next 记一次 (账号, scope) 失败并返回本次冷却时长；scope 为空即账号维度计数。
func (p modelBackoffPolicy) Next(accountID int64, scope string, now time.Time) time.Duration {
	streak := p.Streaks.Fail(accountID, scope, now)
	if len(p.Steps) > 0 {
		return steppedCooldown(streak, p.Steps)
	}
	return escalatingCooldown(streak, p.Base, p.Max)
}

// Apply 记一次失败并按递增时长落 (账号, 模型) 冷却；ok=false 表示拿不到模型、未落冷却。
func (p modelBackoffPolicy) Apply(ctx context.Context, repo AccountRepository, account *Account, model string, t UpstreamThrottle) (ModelCooldown, bool) {
	if account == nil || p.Streaks == nil {
		return ModelCooldown{}, false
	}
	scope := account.modelCooldownScope(ctx, modelCooldownRequestModel(ctx, model))
	if scope == "" {
		slog.Warn("model_backoff_skipped_no_model", "account_id", account.ID, "platform", account.Platform, "status_code", t.StatusCode)
		return ModelCooldown{}, false
	}
	now := time.Now()
	wait := p.Next(account.ID, scope, now)
	return writeAccountModelCooldown(ctx, repo, account, backoffModelCooldown(scope, t, now, wait), now), true
}

// Reset 在 (账号, 模型) 成功一次后清零连续失败计数。
func (p modelBackoffPolicy) Reset(accountID int64, model string) {
	if p.Streaks != nil {
		p.Streaks.Reset(accountID, model)
	}
}

// backoffModelCooldown 组装冷却记录：上游等待照常解析记录，但不采用（apply=false）。
func backoffModelCooldown(scope string, t UpstreamThrottle, now time.Time, wait time.Duration) ModelCooldown {
	cooldown := ModelCooldown{
		Scope:      scope,
		Reason:     modelCooldownReason(t),
		StatusCode: t.StatusCode,
		Message:    modelCooldownMessage(t.Body),
	}
	in := retryAfterInput{statusCode: t.StatusCode, headers: t.Headers, payloads: retryAfterPayloads(t.Body), now: now}
	upstream, source, parsed := parseUpstreamRetryAfter(in)
	return cooldown.withTiming(now, upstream, source, parsed, false, wait)
}

// ── 连续失败计数 ─────────────────────────────────────────────────────────────

// modelFailureStreaks 是按 (账号, 模型) 的进程内连续失败计数器；ttl 内无新失败则计数作废。
type modelFailureStreaks struct {
	mu    sync.Mutex
	ttl   time.Duration
	items map[string]modelFailureStreak
}

type modelFailureStreak struct {
	count int
	last  time.Time
}

func newModelFailureStreaks(ttl time.Duration) *modelFailureStreaks {
	return &modelFailureStreaks{ttl: ttl, items: make(map[string]modelFailureStreak)}
}

func modelFailureStreakKey(accountID int64, model string) string {
	return strconv.FormatInt(accountID, 10) + "|" + strings.ToLower(strings.TrimSpace(model))
}

// Fail 记一次失败，返回当前连续失败次数（≥1）；过期或时钟回拨的旧计数从 1 重新开始。
func (s *modelFailureStreaks) Fail(accountID int64, model string, now time.Time) int {
	key := modelFailureStreakKey(accountID, model)
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.items[key]
	if !ok || now.Sub(cur.last) > s.ttl || now.Before(cur.last) {
		s.evictLocked(now)
		cur = modelFailureStreak{}
	}
	cur.count++
	cur.last = now
	s.items[key] = cur
	return cur.count
}

// Reset 清零 (账号, 模型) 的连续失败计数。
func (s *modelFailureStreaks) Reset(accountID int64, model string) {
	key := modelFailureStreakKey(accountID, model)
	s.mu.Lock()
	delete(s.items, key)
	s.mu.Unlock()
}

// evictLocked 在表满时先清过期项，仍满则随机丢一项，保证内存有界。
func (s *modelFailureStreaks) evictLocked(now time.Time) {
	if len(s.items) < modelFailureStreakMaxEntries {
		return
	}
	for k, v := range s.items {
		if now.Sub(v.last) > s.ttl {
			delete(s.items, k)
		}
	}
	for k := range s.items {
		if len(s.items) < modelFailureStreakMaxEntries {
			return
		}
		delete(s.items, k)
	}
}
