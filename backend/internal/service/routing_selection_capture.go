package service

import (
	"strings"
	"time"
)

// ============================================================================
// 选号时刻标记
// ----------------------------------------------------------------------------
// 分组快照由 ops 写入协程异步生成，比请求最后一次选号晚几百毫秒到数秒。
// 时间窗类状态（模型冷却、临时不可调度、额度窗口）恰好在这段间隙里到期时，
// 按「写入时刻」重算就会给出与选号当时不符的结论——事故 144151 里 g2 的 5s
// 冷却 11:15:11.6 到期，写入协程据此只能说它「状态正常却没被评估」。
//
// 热路径只记两样东西：最后一次选号的开始时刻、调度器实际匹配的平台（一次
// time.Now + 一次字符串赋值，都在轨迹已有的锁内）。写入协程据此按「选号时刻」
// 求值时间窗状态，而不是按写入时刻重新推导：
//
//	selectAccountWithScheduler ──► beginSelection(platform) ──► mark{at, platform, model}
//	                                                                │
//	ops writer ──► attachRoutingGroupSnapshot ──► 以 mark.at 为准判定冷却 / 封锁
//
// 平台：调度器已把请求平台归一（composite / openai 族 → NormalizeOpenAICompatiblePlatform），
// 快照拿它比较账号平台，永远不会拿 "composite" 去比。
// ============================================================================

// routingSelectionMark is the last selection call of a request.
type routingSelectionMark struct {
	at       time.Time
	platform string
	model    string // 调度器本次选号用的模型（OpenAI 族为渠道映射后的 forwardModel）
}

// markSelectionLocked records the start of a selection call; t.mu is held.
func (t *RoutingTrace) markSelectionLocked(platform string) {
	t.selection = routingSelectionMark{at: t.clock(), platform: NormalizeOpenAICompatiblePlatform(platform)}
}

// noteSelectionModel records the model the scheduler selected with; t.mu is
// taken here. 冷却列必须用它推导 scope：请求模型经渠道映射后才是调度模型。
func (t *RoutingTrace) noteSelectionModel(model string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.selection.model = strings.TrimSpace(model)
	t.mu.Unlock()
}

// snapshotModel is the model member state is evaluated against: the
// scheduler's own model when recorded, otherwise the request model.
func (d *RoutingDiagnosis) snapshotModel() string {
	if d.selection.model != "" {
		return d.selection.model
	}
	return d.Model
}

// snapshotTime is the instant member state is evaluated at: the last
// selection call when the trace recorded one, otherwise now.
func (d *RoutingDiagnosis) snapshotTime(now time.Time) time.Time {
	if d.selection.at.IsZero() {
		return now
	}
	return d.selection.at
}

// snapshotPlatform is the platform members are matched against. The
// scheduler's own (normalized) platform wins; a bare composite request
// platform is not an account platform and disables the check.
func (d *RoutingDiagnosis) snapshotPlatform(requestPlatform string) string {
	if d.selection.platform != "" {
		return d.selection.platform
	}
	if requestPlatform == PlatformComposite {
		return ""
	}
	return requestPlatform
}

// poolFullyTraced reports whether the last selection enumerated a pool and
// the trace recorded every account of it, so "absent from the trace" means
// "absent from the scheduler pool".
func (d *RoutingDiagnosis) poolFullyTraced() bool {
	return !d.selection.at.IsZero() && d.PoolSize > 0 && len(d.allCandidates()) >= d.PoolSize
}
