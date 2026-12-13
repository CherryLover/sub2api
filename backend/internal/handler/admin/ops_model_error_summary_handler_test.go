//go:build unit

package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type modelErrorSummaryHandlerRepo struct {
	service.OpsRepository
	filter *service.OpsModelErrorSummaryFilter
}

func (r *modelErrorSummaryHandlerRepo) GetModelErrorRows(_ context.Context, f *service.OpsModelErrorSummaryFilter) (*service.OpsModelErrorRows, error) {
	snapshot := *f
	r.filter = &snapshot
	return &service.OpsModelErrorRows{
		Statuses: []service.OpsModelErrorStatusRow{{Model: "gpt-5", AccountID: 7, StatusCode: 429, Count: 2, LastAt: f.Until}},
	}, nil
}

func modelErrorSummaryGET(repo service.OpsRepository, query string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	ops := service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router.GET("/model-error-summary", NewOpsHandler(ops).GetModelErrorSummary)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/model-error-summary?"+query, nil))
	return recorder
}

func TestOpsModelErrorSummaryHandler_InvalidParameters(t *testing.T) {
	for _, query := range []string{"since=yesterday", "until=2026-13-01", "group_id=0", "group_id=abc"} {
		t.Run(query, func(t *testing.T) {
			repo := &modelErrorSummaryHandlerRepo{}
			recorder := modelErrorSummaryGET(repo, query)
			require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
			require.Nil(t, repo.filter, "invalid params must not reach the repository")
		})
	}
}

func TestOpsModelErrorSummaryHandler_PassesFiltersAndReturnsModels(t *testing.T) {
	repo := &modelErrorSummaryHandlerRepo{}
	recorder := modelErrorSummaryGET(repo, "since=2026-12-10T00:00:00Z&until=2026-12-11T00:00:00Z&platform=openai&group_id=3")
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	require.Equal(t, "openai", repo.filter.Platform)
	require.NotNil(t, repo.filter.GroupID)
	require.EqualValues(t, 3, *repo.filter.GroupID)
	require.True(t, repo.filter.Since.Equal(time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)))
	require.True(t, repo.filter.Until.Equal(time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)))

	var body struct {
		Data struct {
			Models []struct {
				Model        string           `json:"model"`
				Total        int64            `json:"total"`
				Count429     int64            `json:"count_429"`
				AccountCount int              `json:"account_count"`
				Accounts     []map[string]any `json:"accounts"`
			} `json:"models"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.Len(t, body.Data.Models, 1)
	model := body.Data.Models[0]
	require.Equal(t, "gpt-5", model.Model)
	require.EqualValues(t, 2, model.Total)
	require.EqualValues(t, 2, model.Count429)
	require.Equal(t, 1, model.AccountCount)
	require.Equal(t, map[string]any{"429": float64(2)}, model.Accounts[0]["status_counts"])
}
