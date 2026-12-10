package service

import (
	"context"
	"strconv"
	"sync"
	"time"
)

// ============================================================================
// 非 429 冷却的延迟写入：同账号重试期间不冷却，换号 / 放弃时才落库
// ----------------------------------------------------------------------------
// 过载与普通 5xx 允许同账号重试（#86 之前的行为）。但 handler 的"同账号重试"是回到
// 调度器重新选号：若此时已写下 (账号, 模型) 的 5s 冷却，调度器会把刚失败的账号排除，
// 重试落到别的账号上且不计入切换次数——同账号重试名存实亡，号池全冷时直接 503。
//
// 因此 handler 在请求开头装一个延迟箱（WithModelCooldownDeferral）：
//
//	非 429 冷却写入   → 存进箱子（按 账号+模型 去重，保留最新一次）
//	同账号重试         → 什么都不做，账号保持可调度
//	换号 / 放弃        → Flush：按"现在"重新起算冷却并落库
//	请求最终成功       → Discard：账号已恢复，不再冷却
//
// 429 采用上游等待并立即换号，不进箱子。没有装箱子的调用路径照旧立即写入。
// ============================================================================

type modelCooldownDeferralKey struct{}

// ModelCooldownDeferral 是一次请求内待写入的非 429 模型冷却。nil 安全。
type ModelCooldownDeferral struct {
	mu      sync.Mutex
	pending map[string]deferredModelCooldown
}

type deferredModelCooldown struct {
	ctx      context.Context
	repo     AccountRepository
	account  *Account
	cooldown ModelCooldown
	at       time.Time
}

// WithModelCooldownDeferral 给请求上下文装上延迟箱。
func WithModelCooldownDeferral(ctx context.Context) (context.Context, *ModelCooldownDeferral) {
	if ctx == nil {
		ctx = context.Background()
	}
	d := &ModelCooldownDeferral{}
	return context.WithValue(ctx, modelCooldownDeferralKey{}, d), d
}

// ModelCooldownDeferralFromContext 取出本请求的延迟箱；没有时返回 nil。
func ModelCooldownDeferralFromContext(ctx context.Context) *ModelCooldownDeferral {
	if ctx == nil {
		return nil
	}
	d, _ := ctx.Value(modelCooldownDeferralKey{}).(*ModelCooldownDeferral)
	return d
}

// Flush 把箱子里的冷却按"现在"重新起算后落库（换号 / 放弃时调用）。
func (d *ModelCooldownDeferral) Flush() {
	for _, p := range d.take() {
		now := time.Now()
		cooldown := p.cooldown
		cooldown.Until = ceilToSecond(cooldown.Until.Add(now.Sub(p.at)))
		writeAccountModelCooldown(p.ctx, p.repo, p.account, cooldown, now)
	}
}

// Discard 丢弃箱子里的冷却（请求最终成功：账号已恢复）。
func (d *ModelCooldownDeferral) Discard() {
	d.take()
}

// Pending 返回待写入的冷却条数（诊断 / 测试用）。
func (d *ModelCooldownDeferral) Pending() int {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.pending)
}

func (d *ModelCooldownDeferral) take() []deferredModelCooldown {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]deferredModelCooldown, 0, len(d.pending))
	for _, p := range d.pending {
		out = append(out, p)
	}
	d.pending = nil
	return out
}

// deferModelCooldown 在装了延迟箱、且冷却不是 429 时把它存进箱子并返回 true。
// 落库时用的上下文去掉了取消信号与延迟箱本身（Flush 时直接写库）。
func deferModelCooldown(ctx context.Context, repo AccountRepository, account *Account, cooldown ModelCooldown, now time.Time) bool {
	d := ModelCooldownDeferralFromContext(ctx)
	if d == nil || account == nil || cooldown.Scope == "" || cooldown.StatusCode == 429 || cooldown.RetryAfterApplied {
		return false
	}
	writeCtx := context.WithValue(context.WithoutCancel(ctx), modelCooldownDeferralKey{}, (*ModelCooldownDeferral)(nil))
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pending == nil {
		d.pending = make(map[string]deferredModelCooldown)
	}
	key := strconv.FormatInt(account.ID, 10) + "|" + cooldown.Scope
	d.pending[key] = deferredModelCooldown{ctx: writeCtx, repo: repo, account: account, cooldown: cooldown, at: now}
	return true
}
