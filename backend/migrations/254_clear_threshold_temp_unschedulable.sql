-- 调度阈值改为调度期实时判定（RateLimitService.ApplyAccountSchedulingThreshold 只读
-- accounts.extra 用量快照），不再写 temp_unschedulable。清掉历史遗留的阈值停调：
-- 它们把旧快照的 reset_at 固化成"暂停到 X"，上游提前开新窗口后也不会自愈。
-- 仅匹配 source=account_scheduling_threshold 的原因（json.Marshal 紧凑输出，无空格）；
-- 401 / 错误码规则 / 流超时等其它来源的临时停调保持不动。
-- 同事务投递 scheduler_outbox，让调度快照随迁移一起重建。
WITH cleared AS (
    UPDATE accounts
    SET temp_unschedulable_until = NULL,
        temp_unschedulable_reason = NULL,
        updated_at = NOW()
    WHERE deleted_at IS NULL
      AND temp_unschedulable_reason LIKE '%"source":"account_scheduling_threshold"%'
    RETURNING id
)
INSERT INTO scheduler_outbox (event_type, account_id)
SELECT 'account_changed', id
FROM cleared;
