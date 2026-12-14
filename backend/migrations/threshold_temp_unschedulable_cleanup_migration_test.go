package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// 阈值停调改为实时判定后，历史阈值停调必须被清掉；其它来源的临时停调不能被误伤。
func TestClearThresholdTempUnschedulableMigration(t *testing.T) {
	content, err := FS.ReadFile("254_clear_threshold_temp_unschedulable.sql")
	require.NoError(t, err)

	sql := strings.Join(strings.Fields(string(content)), " ")
	require.Contains(t, sql, "SET temp_unschedulable_until = NULL, temp_unschedulable_reason = NULL")
	require.Contains(t, sql, `temp_unschedulable_reason LIKE '%"source":"account_scheduling_threshold"%'`,
		"只能清理 source=account_scheduling_threshold 的停调")
	require.Contains(t, sql, "deleted_at IS NULL")
	require.Contains(t, sql, "INSERT INTO scheduler_outbox (event_type, account_id) SELECT 'account_changed', id FROM cleared;",
		"清理后必须投递 outbox 让调度快照重建")
	require.NotContains(t, strings.ToUpper(sql), "CONCURRENTLY", "事务内迁移不能含 CONCURRENTLY")
}
