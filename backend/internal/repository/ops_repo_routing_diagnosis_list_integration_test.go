//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// 列表在 SQL 层剔除 group_accounts，详情保留完整快照。
func TestListErrorLogs_OmitsGroupAccountsDetailKeepsThem(t *testing.T) {
	ctx := context.Background()
	_, _ = integrationDB.ExecContext(ctx, "TRUNCATE ops_error_logs RESTART IDENTITY CASCADE")
	repo := NewOpsRepository(integrationDB).(*opsRepository)

	id, err := repo.InsertErrorLog(ctx, &service.OpsInsertErrorLogInput{
		ErrorPhase: "routing",
		ErrorType:  "api_error",
		Severity:   "error",
		StatusCode: 503,
		CreatedAt:  time.Now(),
		RoutingDiagnosis: &service.RoutingDiagnosis{
			GroupID:    3,
			PoolSize:   1,
			Candidates: []service.RoutingCandidate{{AccountID: 1, AccountName: "acc-a", Reason: "excluded"}},
			Summary:    &service.RoutingGroupSummary{Total: 2, InPool: 1},
			GroupAccounts: []service.RoutingGroupAccount{
				{AccountID: 1, AccountName: "acc-a", Stage: service.RoutingStageRejected},
				{AccountID: 2, AccountName: "acc-b", Stage: service.RoutingStageNotInPool},
			},
		},
	})
	require.NoError(t, err)

	list, err := repo.ListErrorLogs(ctx, &service.OpsErrorLogFilter{})
	require.NoError(t, err)
	require.Len(t, list.Errors, 1)
	listed := list.Errors[0].RoutingDiagnosis
	require.NotNil(t, listed)
	require.Nil(t, listed.GroupAccounts)
	require.NotNil(t, listed.Summary)
	require.Equal(t, 2, listed.Summary.Total)
	require.Len(t, listed.Candidates, 1)

	detail, err := repo.GetErrorLogByID(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, detail.RoutingDiagnosis)
	require.Len(t, detail.RoutingDiagnosis.GroupAccounts, 2)
}
