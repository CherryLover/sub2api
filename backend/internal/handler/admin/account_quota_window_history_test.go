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

type quotaWindowHistoryHandlerRepoStub struct {
	historyRows   []service.AccountQuotaWindowHistoryRecord
	breakdowns    []service.AccountQuotaWindowModelBreakdown
	lastAccountID int64
	lastWindow    string
	lastLimit     int
}

var _ service.AccountQuotaWindowHistoryRepository = (*quotaWindowHistoryHandlerRepoStub)(nil)

func (s *quotaWindowHistoryHandlerRepoStub) UpsertAccountQuotaWindowObservation(_ context.Context, _ service.AccountQuotaWindowObservation) error {
	return nil
}

func (s *quotaWindowHistoryHandlerRepoStub) UpdateAccountQuotaWindowSnapshot(_ context.Context, _ service.AccountQuotaWindowSnapshotUpdate) error {
	return nil
}

func (s *quotaWindowHistoryHandlerRepoStub) ListDueQuotaWindowHistory(_ context.Context, _ time.Time, _ service.QuotaWindowCursor, _ int) ([]service.AccountQuotaWindowHistoryRecord, error) {
	return nil, nil
}

func (s *quotaWindowHistoryHandlerRepoStub) ListAccountQuotaWindowHistory(_ context.Context, accountID int64, windowType string, limit int) ([]service.AccountQuotaWindowHistoryRecord, error) {
	s.lastAccountID = accountID
	s.lastWindow = windowType
	s.lastLimit = limit
	return s.historyRows, nil
}

func (s *quotaWindowHistoryHandlerRepoStub) GetAccountWindowModelBreakdown(_ context.Context, _ int64, _, _ time.Time) ([]service.AccountQuotaWindowModelBreakdown, error) {
	return s.breakdowns, nil
}

func setupQuotaWindowHistoryRouter(repo *quotaWindowHistoryHandlerRepoStub) (*gin.Engine, *stubAdminService) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	adminSvc := newStubAdminService()
	usageSvc := service.NewAccountUsageService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	usageSvc.SetQuotaWindowHistory(repo, nil)
	h := NewAccountHandler(adminSvc, nil, nil, nil, nil, nil, nil, usageSvc, nil, nil, nil, nil, nil, nil)
	router.GET("/api/v1/admin/accounts/:id/quota-window-history", h.GetQuotaWindowHistory)
	return router, adminSvc
}

type quotaWindowHistoryEnvelope struct {
	Data service.AccountQuotaWindowHistoryResult `json:"data"`
}

func TestAccountQuotaWindowHistory_SuccessAndQueryParams(t *testing.T) {
	winStart := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	winEnd := time.Date(2026, 12, 9, 5, 0, 0, 0, time.UTC)
	repo := &quotaWindowHistoryHandlerRepoStub{
		historyRows: []service.AccountQuotaWindowHistoryRecord{
			{
				ID:              1,
				AccountID:       7,
				Platform:        service.PlatformOpenAI,
				WindowType:      service.QuotaWindowType5h,
				WindowStart:     winStart,
				WindowEnd:       winEnd,
				PeakUtilization: 80.0,
				LastUtilization: 80.0,
				PauseTriggered:  true,
				AccountQuotaWindowUsageTotals: service.AccountQuotaWindowUsageTotals{
					TotalRequests: 40,
					TotalTokens:   80000,
					TotalCost:     4.0,
				},
				Status:         service.QuotaWindowStatusSettled,
				ModelBreakdown: []service.AccountQuotaWindowModelBreakdown{{Model: "gpt-5", Requests: 40, TotalTokens: 80000, Cost: 4.0}},
			},
		},
	}
	router, adminSvc := setupQuotaWindowHistoryRouter(repo)
	adminSvc.getAccountResult = &service.Account{
		ID:       7,
		Name:     "codex-oauth",
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeOAuth,
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/accounts/7/quota-window-history?window_type=5h&limit=20", nil)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var payload quotaWindowHistoryEnvelope
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	require.Equal(t, int64(7), payload.Data.AccountID)
	require.Equal(t, "codex-oauth", payload.Data.AccountName)
	require.True(t, payload.Data.Supported)
	require.Equal(t, []string{"5h", "7d"}, payload.Data.SupportedWindows)
	require.Len(t, payload.Data.Items, 1)
	require.NotNil(t, payload.Data.Items[0].EstimatedFullTokens)
	require.InDelta(t, 100000.0, *payload.Data.Items[0].EstimatedFullTokens, 1e-6)

	require.Equal(t, int64(7), repo.lastAccountID)
	require.Equal(t, "5h", repo.lastWindow)
	require.Equal(t, 20, repo.lastLimit)
}

func TestAccountQuotaWindowHistory_ParamValidation(t *testing.T) {
	router, _ := setupQuotaWindowHistoryRouter(&quotaWindowHistoryHandlerRepoStub{})

	cases := []struct {
		name string
		path string
	}{
		{name: "invalid id", path: "/api/v1/admin/accounts/abc/quota-window-history"},
		{name: "non-positive id", path: "/api/v1/admin/accounts/0/quota-window-history"},
		{name: "invalid window_type", path: "/api/v1/admin/accounts/7/quota-window-history?window_type=30d"},
		{name: "limit too small", path: "/api/v1/admin/accounts/7/quota-window-history?limit=0"},
		{name: "limit too large", path: "/api/v1/admin/accounts/7/quota-window-history?limit=101"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		})
	}
}
