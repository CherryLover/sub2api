package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// vertexModelSyncTokenCache 恒定返回缓存 token，避免测试触达真实 token 端点。
type vertexModelSyncTokenCache struct {
	token string
}

func (c *vertexModelSyncTokenCache) GetAccessToken(context.Context, string) (string, error) {
	return c.token, nil
}

func (c *vertexModelSyncTokenCache) SetAccessToken(context.Context, string, string, time.Duration) error {
	return nil
}

func (c *vertexModelSyncTokenCache) DeleteAccessToken(context.Context, string) error {
	return nil
}

func (c *vertexModelSyncTokenCache) AcquireRefreshLock(context.Context, string, time.Duration) (bool, error) {
	return true, nil
}

func (c *vertexModelSyncTokenCache) ReleaseRefreshLock(context.Context, string) error {
	return nil
}

func vertexModelSyncTestService(upstream *httpUpstreamRecorder) *AccountTestService {
	return &AccountTestService{
		httpUpstream:        upstream,
		cfg:                 upstreamModelSyncTestConfig(),
		geminiTokenProvider: &GeminiTokenProvider{tokenCache: &vertexModelSyncTokenCache{token: "vertex-sa-token"}},
	}
}

func vertexModelSyncTestAccount() *Account {
	proxyID := int64(5)
	return &Account{
		ID:          31,
		Platform:    PlatformGemini,
		Type:        AccountTypeServiceAccount,
		Concurrency: 1,
		ProxyID:     &proxyID,
		Proxy:       &Proxy{ID: proxyID, Protocol: "http", Host: "proxy.local", Port: 8080},
		Credentials: map[string]any{
			"service_account_json": `{"type":"service_account","project_id":"sa-project","client_email":"sync@sa-project.iam.gserviceaccount.com","private_key":"test-private-key"}`,
			"project_id":           "vertex-project",
			"location":             "us-central1",
		},
	}
}

func vertexModelsResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestFetchUpstreamSupportedModelsGeminiServiceAccountFollowsPagination(t *testing.T) {
	t.Parallel()

	upstream := &httpUpstreamRecorder{responses: []*http.Response{
		vertexModelsResponse(http.StatusOK, `{"publisherModels":[
			{"name":"publishers/google/models/gemini-3.8-flash","versionId":"default","launchStage":"GA"},
			{"name":"publishers/google/models/gemini-2.5-flash-preview-tts"},
			{"name":"publishers/google/models/imagen-4.0-generate-001"}
		],"nextPageToken":"page-2"}`),
		vertexModelsResponse(http.StatusOK, `{"publisherModels":[
			{"name":"publishers/google/models/gemini-2.5-pro"},
			{"name":"publishers/google/models/gemini-3.8-flash"}
		]}`),
	}}
	svc := vertexModelSyncTestService(upstream)

	models, err := svc.FetchUpstreamSupportedModels(context.Background(), vertexModelSyncTestAccount())
	require.NoError(t, err)
	require.Equal(t, []string{"gemini-2.5-pro", "gemini-3.8-flash"}, models)
	require.Len(t, upstream.requests, 2)

	first, second := upstream.requests[0], upstream.requests[1]
	// 账号 location 为区域，目录仍走全局 host。
	require.Equal(t, "aiplatform.googleapis.com", first.URL.Host)
	require.Equal(t, "/v1beta1/publishers/google/models", first.URL.Path)
	require.Equal(t, "300", first.URL.Query().Get("pageSize"))
	require.Empty(t, first.URL.Query().Get("pageToken"))
	require.Empty(t, first.URL.Query().Get("view"))
	require.Equal(t, "page-2", second.URL.Query().Get("pageToken"))
	for _, req := range upstream.requests {
		require.Equal(t, "Bearer vertex-sa-token", req.Header.Get("Authorization"))
		require.Equal(t, "vertex-project", req.Header.Get("x-goog-user-project"))
	}
	require.Equal(t, "http://proxy.local:8080", upstream.lastProxyURL)
}

func TestFetchUpstreamSupportedModelsGeminiServiceAccountCapsPages(t *testing.T) {
	t.Parallel()

	responses := make([]*http.Response, 0, vertexPublisherModelsMaxPages+1)
	for i := 0; i <= vertexPublisherModelsMaxPages; i++ {
		responses = append(responses, vertexModelsResponse(http.StatusOK,
			`{"publisherModels":[{"name":"publishers/google/models/gemini-3.8-flash"}],"nextPageToken":"again"}`))
	}
	upstream := &httpUpstreamRecorder{responses: responses}

	models, err := vertexModelSyncTestService(upstream).FetchUpstreamSupportedModels(context.Background(), vertexModelSyncTestAccount())
	require.NoError(t, err)
	require.Equal(t, []string{"gemini-3.8-flash"}, models)
	require.Len(t, upstream.requests, vertexPublisherModelsMaxPages)
}

func TestFetchUpstreamSupportedModelsGeminiServiceAccountSurfacesUpstreamStatus(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound} {
		upstream := &httpUpstreamRecorder{resp: vertexModelsResponse(status, `{"error":{"message":"SECRET_DETAIL"}}`)}

		_, err := vertexModelSyncTestService(upstream).FetchUpstreamSupportedModels(context.Background(), vertexModelSyncTestAccount())
		var syncErr *UpstreamModelSyncError
		require.True(t, errors.As(err, &syncErr))
		require.Equal(t, UpstreamModelSyncErrorUpstream, syncErr.Kind)
		require.Contains(t, syncErr.SafeMessage(), fmt.Sprintf("HTTP %d", status))
		require.NotContains(t, err.Error(), "SECRET_DETAIL")
	}
}

func TestFetchUpstreamSupportedModelsGeminiServiceAccountRequiresTokenProvider(t *testing.T) {
	t.Parallel()

	svc := &AccountTestService{httpUpstream: &httpUpstreamRecorder{}, cfg: upstreamModelSyncTestConfig()}
	_, err := svc.FetchUpstreamSupportedModels(context.Background(), vertexModelSyncTestAccount())

	var syncErr *UpstreamModelSyncError
	require.True(t, errors.As(err, &syncErr))
	require.Equal(t, UpstreamModelSyncErrorConfiguration, syncErr.Kind)
}

func TestParseVertexPublisherModelsPageFiltersNonChatModels(t *testing.T) {
	t.Parallel()

	body := []byte(`{"publisherModels":[
		{"name":"publishers/google/models/gemini-3.8-flash"},
		{"name":"publishers/google/models/gemini-2.5-flash-image"},
		{"name":"publishers/google/models/gemini-2.5-flash-preview-tts"},
		{"name":"publishers/google/models/gemini-2.5-flash-transcribe"},
		{"name":"publishers/google/models/gemini-embedding-001"},
		{"name":"publishers/google/models/gemini-live-2.5-flash"},
		{"name":"publishers/google/models/text-embedding-005"},
		{"name":"publishers/google/models/imagen-4.0-generate-001"},
		{"name":""}
	],"nextPageToken":" next "}`)

	models, nextPageToken, err := parseVertexPublisherModelsPage(body)
	require.NoError(t, err)
	require.Equal(t, []string{"gemini-3.8-flash", "gemini-2.5-flash-image"}, models)
	require.Equal(t, "next", nextPageToken)

	_, _, err = parseVertexPublisherModelsPage([]byte(`not-json`))
	require.Error(t, err)
}

func TestIsVertexGeminiChatModelID(t *testing.T) {
	t.Parallel()

	cases := map[string]bool{
		"gemini-3.8-flash":             true,
		"Gemini-2.5-Pro":               true,
		"gemini-2.5-flash-preview-tts": false,
		"gemini-embedding-001":         false,
		"gemini-live-2.5-flash":        false,
		"chirp-3-transcribe":           false,
		"imagen-4.0-generate-001":      false,
		"":                             false,
	}
	for modelID, want := range cases {
		require.Equal(t, want, isVertexGeminiChatModelID(modelID), modelID)
	}
}

func TestBuildVertexPublisherModelsRequestOmitsEmptyPageToken(t *testing.T) {
	t.Parallel()

	req, err := buildVertexPublisherModelsRequest(context.Background(), "tok", "proj", "")
	require.NoError(t, err)
	require.Equal(t, "https://aiplatform.googleapis.com/v1beta1/publishers/google/models?pageSize=300", req.URL.String())
	require.Equal(t, "proj", req.Header.Get("x-goog-user-project"))
	require.Equal(t, "Bearer tok", req.Header.Get("Authorization"))
}
