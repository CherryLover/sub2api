package service

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// =============================================================================
// OpenAI 阈值排除账号的用量快照刷新器
// =============================================================================
//
// 为什么需要：调度阈值按用量快照实时判定（ratelimit_scheduling_threshold.go）。被排除的
// 账号拿不到流量，响应头不会刷新快照；上游提前重置窗口时若没人去看，账号要一直等到
// 旧 reset_at 才恢复。
//
// 为什么刻意收窄：本仓库刻意没有用量 ticker（见 openai_model_usage_selfheal.go）——
// 周期性打上游既消耗额度又有封号风险。所以这里只碰"当前确实被阈值排除"的 OpenAI OAuth
// 非影子账号，默认 30 分钟一轮、账号间串行，且每账号与管理员额度卡共用同一探针节流闸门
// （openAIProbeCacheTTL），管理员刚看过的账号本轮直接跳过。

// openAICodexSnapshotRefresher 抽象"刷新一个账号的 codex 用量快照"（AccountUsageService 实现，测试可替换）。
type openAICodexSnapshotRefresher interface {
	refreshOpenAICodexSnapshot(ctx context.Context, account *Account) (bool, error)
}

// OpenAIThresholdUsageRefresher 周期性为被调度阈值排除的 OpenAI OAuth 账号刷新用量快照。
type OpenAIThresholdUsageRefresher struct {
	accountRepo AccountRepository
	rateLimit   *RateLimitService
	prober      openAICodexSnapshotRefresher
	interval    time.Duration

	ctx      context.Context
	cancel   context.CancelFunc
	stopOnce sync.Once
	wg       sync.WaitGroup
}

// NewOpenAIThresholdUsageRefresher 构造刷新器；interval <= 0 时 Start 不启动（配置关闭）。
func NewOpenAIThresholdUsageRefresher(
	accountRepo AccountRepository,
	rateLimit *RateLimitService,
	usage *AccountUsageService,
	interval time.Duration,
) *OpenAIThresholdUsageRefresher {
	ctx, cancel := context.WithCancel(context.Background())
	r := &OpenAIThresholdUsageRefresher{
		accountRepo: accountRepo,
		rateLimit:   rateLimit,
		interval:    interval,
		ctx:         ctx,
		cancel:      cancel,
	}
	if usage != nil {
		r.prober = usage
	}
	return r
}

func (r *OpenAIThresholdUsageRefresher) Start() {
	if r == nil || r.accountRepo == nil || r.rateLimit == nil || r.prober == nil || r.interval <= 0 {
		return
	}
	slog.Info("openai_threshold_usage_refresher_started", "interval", r.interval.String())
	r.wg.Add(1)
	go r.loop()
}

func (r *OpenAIThresholdUsageRefresher) Stop() {
	if r == nil {
		return
	}
	r.stopOnce.Do(r.cancel)
	r.wg.Wait()
}

// loop 启动后先等一个周期再首轮刷新，避开进程启动峰。
func (r *OpenAIThresholdUsageRefresher) loop() {
	defer r.wg.Done()
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			r.runOnce(r.ctx)
		case <-r.ctx.Done():
			return
		}
	}
}

func (r *OpenAIThresholdUsageRefresher) runOnce(ctx context.Context) {
	accounts, err := r.accountRepo.ListByPlatform(ctx, PlatformOpenAI)
	if err != nil {
		slog.Warn("openai_threshold_usage_refresh_list_failed", "error", err)
		return
	}
	for _, account := range r.selectTargets(ctx, accounts) {
		if ctx.Err() != nil {
			return
		}
		r.refreshOne(ctx, account)
	}
}

// selectTargets 只挑"可调度但被阈值实时排除"的 OpenAI OAuth 非影子账号；
// 其它原因不可调度的账号（401 冷却、手动停调等）探了也没用，不碰。
func (r *OpenAIThresholdUsageRefresher) selectTargets(ctx context.Context, accounts []Account) []*Account {
	var targets []*Account
	for i := range accounts {
		account := &accounts[i]
		if !account.IsOpenAIOAuth() || account.IsShadow() || !account.IsSchedulable() {
			continue
		}
		if r.rateLimit.ApplyAccountSchedulingThreshold(ctx, account) {
			targets = append(targets, account)
		}
	}
	return targets
}

func (r *OpenAIThresholdUsageRefresher) refreshOne(ctx context.Context, account *Account) {
	probed, err := r.prober.refreshOpenAICodexSnapshot(ctx, account)
	if err != nil {
		slog.Info("openai_threshold_usage_refresh_failed", "account_id", account.ID, "error", err)
		return
	}
	if probed {
		slog.Info("openai_threshold_usage_refreshed", "account_id", account.ID)
	}
}

// refreshOpenAICodexSnapshot 复用管理员额度卡的同一个 /responses 探针（探针自身负责落库，
// UpdateExtra 会同步调度快照）。与额度卡共用每账号节流闸门：闸门未放行时返回 false。
func (s *AccountUsageService) refreshOpenAICodexSnapshot(ctx context.Context, account *Account) (bool, error) {
	if !s.shouldProbeOpenAICodexSnapshot(account.ID, time.Now()) {
		return false, nil
	}
	_, err := s.probeOpenAICodexSnapshot(ctx, account)
	return true, err
}
