package service

import (
	"context"
	"log"
	"sync"
	"time"
)

// ============================================================================
// 失败请求的分组快照取数
// ----------------------------------------------------------------------------
// 只在 ops 错误日志写入协程里运行（异步、成批），网关成功热路径零开销。
// 同一批里同一分组只取一次账号；再叠一层秒级 TTL 缓存，兜住整组故障时的
// 错误风暴。缓存里的 Account 只读不碰：Account 带惰性缓存字段，每批先拷贝
// 再交给诊断，避免跨协程数据竞争。
//
// 存储降载：同一分组 30 秒内只存一份完整 group_accounts，其余条目只留
// summary + 没能承接的账号（见 trimRoutingGroupSnapshot），错误风暴时
// 不再每行重复写 200 个健康账号。
//
// 求值时刻：账号与负载每批每组只取一次；调度封锁则按每条诊断各自的「最后
// 一次选号时刻」求值（diagnoseAccountSchedulingAt），写入晚于选号期间到期的
// 冷却 / 临时封锁不会被抹掉。
// ============================================================================

const (
	routingGroupSnapshotTimeout  = 2 * time.Second
	routingGroupAccountsCacheTTL = 2 * time.Second
	routingGroupAccountsCacheMax = 256

	routingGroupFullSnapshotInterval  = 30 * time.Second
	routingGroupFullSnapshotMaxGroups = 1024
)

type routingGroupAccountsEntry struct {
	at       time.Time
	accounts []Account
}

// routingGroupAccountsCache is a tiny TTL cache of group members; the zero
// value is ready to use.
type routingGroupAccountsCache struct {
	mu      sync.Mutex
	entries map[int64]routingGroupAccountsEntry
}

func (c *routingGroupAccountsCache) get(groupID int64, now time.Time) ([]Account, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[groupID]
	if !ok || now.Sub(e.at) > routingGroupAccountsCacheTTL {
		return nil, false
	}
	return e.accounts, true
}

func (c *routingGroupAccountsCache) put(groupID int64, accounts []Account, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= routingGroupAccountsCacheMax {
		c.entries = make(map[int64]routingGroupAccountsEntry)
	}
	c.entries[groupID] = routingGroupAccountsEntry{at: now, accounts: accounts}
}

// routingGroupSnapshotGate lets one full snapshot per group through each
// interval; the zero value is ready to use.
type routingGroupSnapshotGate struct {
	mu   sync.Mutex
	last map[int64]time.Time
}

// allowFull reports whether groupID may store a full snapshot now, and
// records the grant. Bounded: the map is reset once it reaches the cap.
func (g *routingGroupSnapshotGate) allowFull(groupID int64, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if at, ok := g.last[groupID]; ok && now.Sub(at) < routingGroupFullSnapshotInterval {
		return false
	}
	if g.last == nil || len(g.last) >= routingGroupFullSnapshotMaxGroups {
		g.last = make(map[int64]time.Time)
	}
	g.last[groupID] = now
	return true
}

// attachRoutingGroupSnapshots adds the group-wide account snapshot to every
// entry carrying a routing diagnosis. Best effort: failures leave it nil.
func (s *OpsService) attachRoutingGroupSnapshots(ctx context.Context, entries []*OpsInsertErrorLogInput) {
	if s == nil || s.accountRepo == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, routingGroupSnapshotTimeout)
	defer cancel()
	quotaCtx := s.openAIGatewayService.withOpenAIQuotaAutoPauseContext(ctx)
	groups := make(map[int64]*routingGroupState)
	for _, e := range entries {
		d := routingDiagnosisNeedingSnapshot(e)
		if d == nil {
			continue
		}
		group, loaded := groups[d.GroupID]
		if !loaded {
			group = s.loadRoutingGroupState(ctx, d.GroupID)
			groups[d.GroupID] = group
		}
		members := s.routingGroupMembersAt(quotaCtx, group, d.snapshotTime(time.Now()))
		attachRoutingGroupSnapshot(quotaCtx, d, members, e.Platform)
		s.throttleRoutingGroupSnapshot(d, time.Now())
	}
}

// throttleRoutingGroupSnapshot trims d to a partial snapshot unless it is the
// first full one for its group within the interval.
func (s *OpsService) throttleRoutingGroupSnapshot(d *RoutingDiagnosis, now time.Time) {
	if d.GroupAccounts == nil || s.routingSnapshotGate.allowFull(d.GroupID, now) {
		return
	}
	trimRoutingGroupSnapshot(d)
}

func routingDiagnosisNeedingSnapshot(e *OpsInsertErrorLogInput) *RoutingDiagnosis {
	if e == nil || e.RoutingDiagnosis == nil {
		return nil
	}
	d := e.RoutingDiagnosis
	if d.GroupID <= 0 || d.GroupAccounts != nil {
		return nil
	}
	return d
}

// routingGroupState is one group's members and live load (current + waiting),
// loaded once per batch.
type routingGroupState struct {
	accounts []*Account
	loads    map[int64]*AccountLoadInfo
}

// loadRoutingGroupState returns the group members with their live load; nil
// when the group cannot be loaded.
func (s *OpsService) loadRoutingGroupState(ctx context.Context, groupID int64) *routingGroupState {
	accounts, err := s.routingGroupAccounts(ctx, groupID)
	if err != nil {
		log.Printf("[Ops] routing group snapshot: load group %d failed: %v", groupID, err)
		return nil
	}
	ptrs := make([]*Account, len(accounts))
	for i := range accounts {
		ptrs[i] = &accounts[i]
	}
	return &routingGroupState{accounts: ptrs, loads: s.routingGroupLoads(ctx, ptrs)}
}

// routingGroupMembersAt evaluates the members' scheduling blocks as of at.
func (s *OpsService) routingGroupMembersAt(quotaCtx context.Context, g *routingGroupState, at time.Time) []routingGroupMember {
	if g == nil {
		return nil
	}
	scheduling := s.openAIGatewayService.diagnoseAccountSchedulingAt(quotaCtx, g.accounts, at)
	out := make([]routingGroupMember, len(g.accounts))
	for i, a := range g.accounts {
		out[i] = routingGroupMember{
			account:      a,
			scheduling:   scheduling[a.ID],
			load:         g.loads[a.ID],
			quotaLimited: routingQuotaLimited(quotaCtx, a),
		}
	}
	return out
}

// routingGroupAccounts returns a private copy of the group members (all
// statuses), served from the TTL cache when fresh.
func (s *OpsService) routingGroupAccounts(ctx context.Context, groupID int64) ([]Account, error) {
	now := time.Now()
	cached, ok := s.routingGroupCache.get(groupID, now)
	if !ok {
		var err error
		cached, err = s.accountRepo.ListAllWithFilters(ctx, "", "", "", "", groupID, "")
		if err != nil {
			return nil, err
		}
		s.routingGroupCache.put(groupID, cached, now)
	}
	return append([]Account(nil), cached...), nil
}

// routingGroupLoads batch-reads current and waiting counts (one Redis round
// trip for the whole group, same source as GetAccountWaitingCount).
func (s *OpsService) routingGroupLoads(ctx context.Context, accounts []*Account) map[int64]*AccountLoadInfo {
	if s.concurrencyService == nil || len(accounts) == 0 {
		return nil
	}
	reqs := make([]AccountWithConcurrency, len(accounts))
	for i, a := range accounts {
		reqs[i] = AccountWithConcurrency{ID: a.ID, MaxConcurrency: a.EffectiveLoadFactor()}
	}
	loads, err := s.concurrencyService.GetAccountsLoadBatch(ctx, reqs)
	if err != nil {
		log.Printf("[Ops] routing group snapshot: load concurrency failed: %v", err)
		return nil
	}
	return loads
}
