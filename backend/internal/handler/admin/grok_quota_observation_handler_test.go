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

type grokObservationHandlerRepoStub struct {
	filter service.GrokQuotaObservationFilter
	rows   []service.GrokQuotaObservation
}

func (s *grokObservationHandlerRepoStub) InsertGrokQuotaObservations(context.Context, []service.GrokQuotaObservation) error {
	return nil
}

func (s *grokObservationHandlerRepoStub) ListGrokQuotaObservations(_ context.Context, f service.GrokQuotaObservationFilter) ([]service.GrokQuotaObservation, error) {
	s.filter = f
	return s.rows, nil
}

func (s *grokObservationHandlerRepoStub) DeleteGrokQuotaObservationsBefore(context.Context, time.Time, int) (int64, error) {
	return 0, nil
}

func setupGrokObservationRouter(repo *grokObservationHandlerRepoStub) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	h := NewGrokQuotaObservationHandler(service.NewGrokQuotaObserver(repo))
	router.GET("/api/v1/admin/grok-quota-observations", h.List)
	return router
}

func doGrokObservationRequest(router *gin.Engine, query string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/grok-quota-observations"+query, nil)
	router.ServeHTTP(rec, req)
	return rec
}

func TestGrokQuotaObservationHandler_ListParsesFilter(t *testing.T) {
	repo := &grokObservationHandlerRepoStub{rows: []service.GrokQuotaObservation{{ID: 1, AccountID: 5, Source: "error"}}}
	router := setupGrokObservationRouter(repo)

	rec := doGrokObservationRequest(router, "?account_id=5&model=grok-4.7&since=2026-12-01T00:00:00Z&until=1765324800&limit=20")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, int64(5), repo.filter.AccountID)
	require.Equal(t, "grok-4.7", repo.filter.Model)
	require.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), repo.filter.Since.UTC())
	require.Equal(t, int64(1765324800), repo.filter.Until.Unix())
	require.Equal(t, 20, repo.filter.Limit)

	var body struct {
		Code int `json:"code"`
		Data struct {
			Items []service.GrokQuotaObservation `json:"items"`
			Count int                            `json:"count"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, 1, body.Data.Count)
	require.Equal(t, int64(5), body.Data.Items[0].AccountID)
}

func TestGrokQuotaObservationHandler_DefaultsLimit(t *testing.T) {
	repo := &grokObservationHandlerRepoStub{}
	rec := doGrokObservationRequest(setupGrokObservationRouter(repo), "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, service.GrokQuotaObservationDefaultLimit, repo.filter.Limit)
	require.Zero(t, repo.filter.AccountID)
	require.Nil(t, repo.filter.Since)
}

func TestGrokQuotaObservationHandler_RejectsBadInput(t *testing.T) {
	router := setupGrokObservationRouter(&grokObservationHandlerRepoStub{})
	for _, query := range []string{
		"?account_id=abc",
		"?account_id=-1",
		"?since=yesterday",
		"?limit=0",
		"?limit=5001",
		"?since=2026-12-02T00:00:00Z&until=2026-12-01T00:00:00Z",
	} {
		rec := doGrokObservationRequest(router, query)
		require.Equal(t, http.StatusBadRequest, rec.Code, query)
	}
}

func TestGrokQuotaObservationHandler_UnavailableWithoutObserver(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/admin/grok-quota-observations", NewGrokQuotaObservationHandler(nil).List)
	rec := doGrokObservationRequest(router, "")
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
}
