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
// ============================================================================

const (
	routingGroupSnapshotTimeout  = 2 * time.Second
	routingGroupAccountsCacheTTL = 2 * time.Second
	routingGroupAccountsCacheMax = 256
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

// attachRoutingGroupSnapshots adds the group-wide account snapshot to every
// entry carrying a routing diagnosis. Best effort: failures leave it nil.
func (s *OpsService) attachRoutingGroupSnapshots(ctx context.Context, entries []*OpsInsertErrorLogInput) {
	if s == nil || s.accountRepo == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, routingGroupSnapshotTimeout)
	defer cancel()
	members := make(map[int64][]routingGroupMember)
	for _, e := range entries {
		d := routingDiagnosisNeedingSnapshot(e)
		if d == nil {
			continue
		}
		group, loaded := members[d.GroupID]
		if !loaded {
			group = s.loadRoutingGroupMembers(ctx, d.GroupID)
			members[d.GroupID] = group
		}
		attachRoutingGroupSnapshot(d, group, e.Platform)
	}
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

// loadRoutingGroupMembers returns the group members with their scheduling
// diagnosis and live load; nil when the group cannot be loaded.
func (s *OpsService) loadRoutingGroupMembers(ctx context.Context, groupID int64) []routingGroupMember {
	accounts, err := s.routingGroupAccounts(ctx, groupID)
	if err != nil {
		log.Printf("[Ops] routing group snapshot: load group %d failed: %v", groupID, err)
		return nil
	}
	ptrs := make([]*Account, len(accounts))
	for i := range accounts {
		ptrs[i] = &accounts[i]
	}
	scheduling := s.openAIGatewayService.DiagnoseAccountScheduling(ctx, ptrs)
	loads := s.routingGroupLoads(ctx, ptrs)
	out := make([]routingGroupMember, len(ptrs))
	for i, a := range ptrs {
		out[i] = routingGroupMember{account: a, scheduling: scheduling[a.ID], load: loads[a.ID]}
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
