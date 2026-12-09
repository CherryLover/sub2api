# 账号 5h / 7d 配额周期历史追踪（Account Quota Window History）

## 1. 功能定位

部分订阅制上游账号以 **5 小时（5h）** 和 **7 天（7d）** 滑动/重置周期控制配额，但上游仅暴露百分比利用率（`utilization`）与重置时间（`resets_at`），不公开绝对 Token 或费用上限。

`account_quota_window_history` 将每一期时间窗口的：
- **峰值利用率**（`peak_utilization`）与最新利用率（`last_utilization`）
- **是否触发调度阈值停调**（`pause_triggered`）
- **总请求数 / 总 Token / 四类 Token 明细 / 账号口径费用 / 用户口径费用**
- **按模型拆分的用量明细**（`model_breakdown`，按展示模型 + 上游模型聚合）

持久化到数据库并按期封存，结合 **满额折算估算**，支持长期跨期对比，用于判断上游是否存在暗降额度、模型权重变化或周期容量缩水。

---

## 2. 上游账号支持范围

### 首批支持的账号类型（`supported = true`）

判定逻辑见 `service.SupportsQuotaWindowHistory`：

| 平台 | 账号类型 | 支持窗口 | 水位数据来源 |
| --- | --- | --- | --- |
| `openai` | `oauth` | `5h`, `7d` | Codex 响应头 / `/wham/usage` 探测快照（`codex_5h_*` / `codex_7d_*`） |
| `anthropic` | `oauth` | `5h`, `7d` | 主动 `/api/oauth/usage` 与响应头被动采样 |
| `anthropic` | `setup-token` | `5h`, `7d` | 响应头被动采样与 `session_window` |

### 暂不支持的账号类型（`supported = false`）

以下账号无标准上游 5h/7d 百分比重置窗口，查询接口会正常返回 `supported: false` 与空 `items`：
- **API Key 类型账号**（OpenAI / Anthropic 等按量付费账号）
- **Gemini / Vertex**（日配额 RPD / 分钟 RPM 体系）
- **Antigravity**（按模型独立配额与 AI Credits 体系）
- **Grok / xAI**（滚动请求/Token 窗口与月度账单体系）
- **国产供应商（Kimi / Zhipu / DeepSeek 等）**（后续可按需扩展）

---

## 3. 数据结构与封存机制

### 代码结构

```
backend/
├── migrations/250_account_quota_window_history.sql        建表、唯一锚点、查询/活跃期索引
├── internal/repository/
│   └── account_quota_window_history_repo.go               唯一仓储：容忍度 upsert、快照回写/封存、游标分页、usage_logs 聚合
├── internal/service/
│   ├── account_quota_window_history.go                    领域类型、仓储契约、支持判定、窗口锚点与容忍度
│   ├── account_quota_window_observe.go                    写入侧：UsageInfo / 停调决策 → 观测 → 投递 worker
│   ├── account_quota_window_worker.go                     写入侧：AccountQuotaWindowWorker（观测落库 + 定时聚合封存）
│   └── account_quota_window_query.go                      读取侧：历史列表、当前期实时合并、满额折算
├── internal/handler/admin/account_quota_window_history.go  GET /admin/accounts/:id/quota-window-history
└── cmd/server/wire*.go                                     ProvideAccountQuotaWindowWorker 构造即 Start，provideCleanup 中 Stop
```

依赖方向单向：`AccountUsageService` / `RateLimitService` 只持有 worker 指针并投递观测，
worker 是 `account_quota_window_history` 表的**唯一写入者**；查询侧只读仓储。
`ProvideAccountQuotaWindowWorker` 通过 `SetQuotaWindowHistory` / `SetQuotaWindowWorker` 回填依赖，
未接线（单测、nil）时所有入口均为空操作。

### 表结构与唯一锚点

迁移文件：`backend/migrations/250_account_quota_window_history.sql`，表名 `account_quota_window_history`。

- **周期唯一锚点**：`UNIQUE (account_id, window_type, window_end)`
  - `window_end` 为该期上游重置时间 `resets_at`（UTC 按秒截断）。
  - `window_start` 为 `window_end - 5h`（5h 窗口）或 `window_end - 7d`（7d 窗口）。
- **锚点容忍度**（`service.QuotaWindowAnchorTolerance = 2 分钟`）：OpenAI 的 `resets_at` 由「响应时刻 + `reset_after_seconds`」推算，
  每次观测会漂移 1~2 秒。写入时先在 `window_end ± 2 分钟` 内查找同账号同窗口类型最接近的一行，命中即视为同一期；
  查询侧合并实时窗口时使用同一容忍度。2 分钟远小于 5h，不会误并相邻两期。
- **索引**：
  - `UNIQUE (account_id, window_type, window_end)`：唯一约束，同时服务容忍度区间查找。
  - `idx_account_quota_window_history_lookup (account_id, window_type, window_end DESC)`：按账号倒序查询历史。
  - `idx_account_quota_window_history_active (status, window_end) WHERE status = 'active'`：后台封存扫描（部分索引，只含活跃期）。
- `usage_logs` 聚合条件 `account_id = ? AND created_at >= ? AND created_at < ?`，命中
  `idx_usage_logs_account_created_at (account_id, created_at)`（迁移 `010`）。

### 实时水位采集（AccountQuotaWindowWorker · observe loop）

- 触发点：
  - `AccountUsageService` 读取/刷新 `UsageInfo`（主动查询、被动快照、OpenAI 用量）后调用 `observeQuotaWindows`；
  - `RateLimitService.ApplyAccountSchedulingThreshold` 命中 5h/7d 停调阈值时调用 `worker.ObservePause`（`pause_triggered = true`）。
- 观测只针对**尚未结束**的窗口（`window_end > now`），陈旧快照直接丢弃，避免事后补出残缺周期。
- 投递：容量 1024 的有界队列，`Enqueue` 非阻塞，队满丢弃并计数，下一轮封存时汇总告警
  （`account_quota_window_observations_dropped`），热路径永不阻塞、永不派生无界 goroutine。
- 落库：单协程顺序消费，每次写入 5s 超时（派生自 worker 生命周期 ctx，Stop 时立即取消）+ `recover`。
  同进程内不存在并发写同一期的竞争；同一期水位与停调标记未变化的重复观测在内存中去重，消除账号列表批量刷新的写放大。
- 幂等 upsert（仅作用于 `status = 'active'` 行，已封存行永不改写）：
  - `peak_utilization = GREATEST(existing, new)`
  - `last_utilization = new`
  - `pause_triggered = existing OR new`
  - 容忍区间内无任何行时才插入；`ON CONFLICT` 兜底多实例同时插入同一 `window_end`。

### 定时聚合与自动封存（AccountQuotaWindowWorker · settle loop）

- 独立 worker，随 wire 构造启动，随 `provideCleanup` 停止（取消 ctx 并等待协程退出）；与 `UsageCleanupService` 完全解耦。
- 首次延迟 **1 分钟**，之后每 **10 分钟** 一轮，单轮超时 5 分钟。
- 以 `id` 游标分页（每页 200，最多 50 页）扫描全部 `status = 'active'` 记录，活跃期再多也不会饿死。
- 对每条记录从 `usage_logs` 聚合 `[window_start, min(now, window_end))` 的按模型明细
  （按 `COALESCE(NULLIF(TRIM(requested_model), ''), model)` + `COALESCE(upstream_model, '')` 分组）并写回汇总快照。
- 当 `now >= window_end + 2 分钟`（缓冲期吸收异步落库的迟到 `usage_logs`）时，同一条 UPDATE 内封存为
  `status = 'settled'` 并写入 `settled_at`。单条失败只记日志，下一轮重试；回写本身幂等。
- 多实例部署时每个实例都会执行封存扫描，结果幂等，仅有重复计算开销。

### 查询实时合并

- 已封存（`settled`）往期直接返回封存快照；
- 当前活跃期（`active`，含尚未落库的当前窗口）从账号内存快照取实时水位（不发起任何上游探测），
  并实时从 `usage_logs` 聚合最新总用量与 `model_breakdown`；单期聚合失败时保留库内快照并记日志。
- 尚未落库的当前期以 `id = 0` 返回。
- 排序：`window_end` 降序，同一时刻 `5h` 在 `7d` 之前；截断到 `limit` 后计算满额折算。

---

## 4. 满额折算估算口径

为方便在不同峰值利用率之间横向对比上游真实额度是否缩水，查询接口为每条周期实时计算以下只读估算字段：

- **生效条件**：`peak_utilization >= 5`（即利用率达到 5% 及以上，避免极低利用率采样放大误差）。
- **计算公式**：
  - `ratio = peak_utilization / 100.0`
  - `estimated_full_requests = total_requests / ratio`
  - `estimated_full_tokens = total_tokens / ratio`
  - `estimated_full_cost = total_cost / ratio`（基于账号口径费用）
- 当 `peak_utilization < 5` 时，上述三个字段均为 `null`。

> 注意：满额折算基于当期实际模型分布线性外推；若跨期模型结构变化较大（例如 Opus 与 Sonnet 占比变化），建议结合 `model_breakdown` 共同判断。

---

## 5. Admin API 说明

### 端点

```
GET /api/v1/admin/accounts/:id/quota-window-history
```

### 查询参数

| 参数 | 类型 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- | --- |
| `window_type` | string | 否 | 空（全部） | 窗口类型过滤，支持 `5h`、`7d` |
| `limit` | int | 否 | `30` | 返回条数上限，范围 `1..100` |

参数非法（`id` 非正整数、`window_type` 非 `5h`/`7d`、`limit` 越界）返回 `400`；账号不存在返回 `404`。

### 响应示例

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "account_id": 7,
    "account_name": "codex-oauth-01",
    "platform": "openai",
    "account_type": "oauth",
    "supported": true,
    "supported_windows": ["5h", "7d"],
    "items": [
      {
        "id": 102,
        "account_id": 7,
        "platform": "openai",
        "window_type": "5h",
        "window_start": "2026-12-09T00:00:00Z",
        "window_end": "2026-12-09T05:00:00Z",
        "peak_utilization": 80,
        "last_utilization": 80,
        "pause_triggered": true,
        "total_requests": 40,
        "total_tokens": 80000,
        "input_tokens": 50000,
        "output_tokens": 20000,
        "cache_read_tokens": 8000,
        "cache_creation_tokens": 2000,
        "total_cost": 4.0,
        "total_user_cost": 4.8,
        "model_breakdown": [
          {
            "model": "gpt-5",
            "upstream_model": "gpt-5-codex",
            "requests": 40,
            "total_tokens": 80000,
            "input_tokens": 50000,
            "output_tokens": 20000,
            "cache_read_tokens": 8000,
            "cache_creation_tokens": 2000,
            "cost": 4.0,
            "user_cost": 4.8
          }
        ],
        "status": "settled",
        "settled_at": "2026-12-09T05:02:10Z",
        "created_at": "2026-12-09T00:10:00Z",
        "updated_at": "2026-12-09T05:02:10Z",
        "estimated_full_requests": 50,
        "estimated_full_tokens": 100000,
        "estimated_full_cost": 5.0
      }
    ]
  }
}
```
