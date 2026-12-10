package service

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"
)

// ============================================================================
// 非 429 冷却的延迟写入：同账号重试期间不冷却，离开该账号时才落库
// ----------------------------------------------------------------------------
// 过载与普通 5xx 允许同账号重试（#86 之前的行为）。但 handler 的"同账号重试"是回到
// 调度器重新选号：若此时已写下 (账号, 模型) 的 5s 冷却，调度器会把刚失败的账号排除，
// 重试落到别的账号上且不计入切换次数——同账号重试名存实亡，号池全冷时直接 503。
//
// 因此 handler 在请求开头装一个延迟箱（WithModelCooldownDeferral），箱子按账号管理：
//
//	非 429 冷却写入        → 存进箱子（按 账号+模型 去重，保留最新一次）
//	尝试结束 Attempt(X,err) → 其它账号的待写冷却落库（请求已离开它们）；
//	                          err==nil（X 成功）时丢弃 X 自己的——X 已恢复
//	换号 Flush / 请求结束   → 剩余全部落库（失败、放弃、流已开始后出错、客户端断开）
//
// 落库时按"现在"重新起算冷却，并把它补记到该账号最近一次失败的路由尝试上；
// 被丢弃的冷却从不出现在诊断里。429 采用上游等待并立即换号，不进箱子。
// 没有装箱子的调用路径照旧立即写入。
// ============================================================================

type modelCooldownDeferralKey struct{}

// ModelCooldownDeferral 是一次请求内待写入的非 429 模型冷却。nil 安全。
type ModelCooldownDeferral struct {
	mu      sync.Mutex
	pending map[string]deferredModelCooldown
}

type deferredModelCooldown struct {
	ctx      context.Context
	trace    *RoutingTrace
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

// Attempt 报告一次上游尝试结束：其它账号的待写冷却落库；本账号成功时丢弃它自己的。
func (d *ModelCooldownDeferral) Attempt(accountID int64, err error) {
	if err == nil {
		d.take(func(id int64) bool { return id == accountID })
	}
	flushDeferredModelCooldowns(d.take(func(id int64) bool { return id != accountID }))
}

// Flush 把箱子里的全部冷却落库（换号 / 请求结束时调用）。
func (d *ModelCooldownDeferral) Flush() {
	flushDeferredModelCooldowns(d.take(func(int64) bool { return true }))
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

// take 取出（并移除）账号满足 match 的待写冷却。
func (d *ModelCooldownDeferral) take(match func(accountID int64) bool) []deferredModelCooldown {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []deferredModelCooldown
	for key, p := range d.pending {
		if match(p.account.ID) {
			out = append(out, p)
			delete(d.pending, key)
		}
	}
	return out
}

// flushDeferredModelCooldowns 按"现在"重新起算冷却后落库，并补记到路由轨迹。
func flushDeferredModelCooldowns(pending []deferredModelCooldown) {
	for _, p := range pending {
		now := time.Now()
		cooldown := p.cooldown
		cooldown.Until = ceilToSecond(cooldown.Until.Add(now.Sub(p.at)))
		written := writeAccountModelCooldown(p.ctx, p.repo, p.account, cooldown, now)
		p.trace.NoteFlushedModelCooldown(p.account.ID, written)
	}
}

// deferModelCooldown 在装了延迟箱、且冷却不是 429 时把它存进箱子并返回 true。
// 存入新账号的冷却说明请求已离开其它账号：先把它们的待写冷却落库。
// 落库用的上下文去掉了取消信号、延迟箱与路由轨迹（轨迹由 flush 显式补记）。
func deferModelCooldown(ctx context.Context, repo AccountRepository, account *Account, cooldown ModelCooldown, now time.Time) bool {
	d := ModelCooldownDeferralFromContext(ctx)
	if d == nil || account == nil || cooldown.Scope == "" || cooldown.StatusCode == 429 || cooldown.RetryAfterApplied {
		return false
	}
	d.Attempt(account.ID, errModelCooldownDeferred)
	writeCtx := context.WithoutCancel(ctx)
	writeCtx = context.WithValue(writeCtx, modelCooldownDeferralKey{}, (*ModelCooldownDeferral)(nil))
	writeCtx = context.WithValue(writeCtx, routingTraceContextKey{}, (*RoutingTrace)(nil))
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pending == nil {
		d.pending = make(map[string]deferredModelCooldown)
	}
	key := strconv.FormatInt(account.ID, 10) + "|" + cooldown.Scope
	d.pending[key] = deferredModelCooldown{ctx: writeCtx, trace: RoutingTraceFromContext(ctx), repo: repo, account: account, cooldown: cooldown, at: now}
	return true
}

// errModelCooldownDeferred 只用来以"失败"语义调用 Attempt（不丢弃本账号的待写冷却）。
var errModelCooldownDeferred = errors.New("model cooldown deferred")
