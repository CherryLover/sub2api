//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestListErrorLogsReadsRequestBodyBytes(t *testing.T) {
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM ops_error_logs e`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

	createdAt := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	rows := sqlmock.NewRows([]string{
		"id",
		"created_at",
		"error_phase",
		"error_type",
		"error_owner",
		"error_source",
		"severity",
		"status_code",
		"platform",
		"model",
		"resolved",
		"resolved_at",
		"resolved_by_user_id",
		"resolved_by_user_name",
		"client_request_id",
		"request_id",
		"error_message",
		"user_id",
		"user_email",
		"api_key_id",
		"account_id",
		"account_name",
		"group_id",
		"group_name",
		"client_ip",
		"request_path",
		"stream",
		"inbound_endpoint",
		"upstream_endpoint",
		"requested_model",
		"upstream_model",
		"user_agent",
		"request_type",
		"api_key_name",
		"api_key_deleted_at",
		"request_body_bytes",
		"routing_diagnosis",
		"client_status_code",
		"upstream_status_code",
		"error_reason",
		"upstream_error_message",
	}).
		AddRow(
			1, createdAt, "request", "invalid_request_error", "client", "client_request",
			"warning", 413, "openai", "gpt-5", false, nil, nil, "",
			"client-1", "request-1", "request body too large", nil, "",
			nil, nil, "", nil, "", nil, "/v1/responses", false,
			"/v1/responses", "", "gpt-5", "", "test-agent", nil, "", nil, int64(8995454), nil,
			413, nil, "", "",
		).
		AddRow(
			2, createdAt, "routing", "api_error", "platform", "gateway",
			"error", 503, "openai", "gpt-5", false, nil, nil, "",
			"client-2", "request-2", "Service temporarily unavailable", nil, "",
			nil, nil, "", nil, "", nil, "/v1/responses", false,
			"/v1/responses", "", "gpt-5", "", "test-agent", nil, "", nil, nil,
			`{"pool_size":2,"reason":"model_rate_limited","candidates":[{"account_id":7,"account_name":"acc-7","checks":{"platform":true,"schedulable":true,"quota":false},"reason":"model_rate_limited","load_current":0,"load_max":0}]}`,
			503, 429, "model_rate_limited", "rate limited upstream",
		)

	mock.ExpectQuery(`(?s)SELECT\s+e\.id,.*e\.request_body_bytes,\s+\(CASE.*'upstream_headers'.*ELSE e\.routing_diagnosis - 'group_accounts'\s+END\)::text,\s+COALESCE\(e\.status_code, 0\),\s+e\.upstream_status_code,\s+COALESCE\(e\.error_reason, ''\),\s+COALESCE\(e\.upstream_error_message, ''\)\s+FROM ops_error_logs e.*LIMIT \$1 OFFSET \$2`).
		WithArgs(20, 0).
		WillReturnRows(rows)

	repo := &opsRepository{db: db}
	got, err := repo.ListErrorLogs(context.Background(), &service.OpsErrorLogFilter{})
	require.NoError(t, err)
	require.Equal(t, 2, got.Total)
	require.Len(t, got.Errors, 2)
	require.NotNil(t, got.Errors[0].RequestBodyBytes)
	require.EqualValues(t, 8995454, *got.Errors[0].RequestBodyBytes)
	require.Nil(t, got.Errors[1].RequestBodyBytes)
	require.Nil(t, got.Errors[0].RoutingDiagnosis)
	require.NotNil(t, got.Errors[1].RoutingDiagnosis)
	require.Equal(t, 2, got.Errors[1].RoutingDiagnosis.PoolSize)
	require.Equal(t, "model_rate_limited", got.Errors[1].RoutingDiagnosis.Reason)
	require.Len(t, got.Errors[1].RoutingDiagnosis.Candidates, 1)
	require.Equal(t, int64(7), got.Errors[1].RoutingDiagnosis.Candidates[0].AccountID)
	require.Equal(t, map[string]bool{"platform": true, "schedulable": true, "quota": false}, got.Errors[1].RoutingDiagnosis.Candidates[0].Checks)
	require.Equal(t, 413, got.Errors[0].Raw.ClientStatusCode)
	require.Nil(t, got.Errors[0].Raw.UpstreamStatusCode)
	require.Equal(t, 503, got.Errors[1].Raw.ClientStatusCode)
	require.NotNil(t, got.Errors[1].Raw.UpstreamStatusCode)
	require.Equal(t, 429, *got.Errors[1].Raw.UpstreamStatusCode)
	require.Equal(t, "model_rate_limited", got.Errors[1].Raw.ErrorReason)
	require.Equal(t, "rate limited upstream", got.Errors[1].Raw.UpstreamErrorMessage)
	require.NoError(t, mock.ExpectationsWereMet())
}
