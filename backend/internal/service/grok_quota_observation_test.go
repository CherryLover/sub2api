//go:build unit

package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	"github.com/stretchr/testify/require"
)

func grokObservationTestHeaders() http.Header {
	h := http.Header{}
	h.Set("x-ratelimit-limit-requests", "8300")
	h.Set("x-ratelimit-remaining-requests", "8291")
	h.Set("x-ratelimit-limit-tokens", "53000000")
	h.Set("x-ratelimit-remaining-tokens", "52468419")
	h.Set("x-ratelimit-reset-tokens", "60")
	h.Set("Retry-After", "12")
	h.Set("X-Xai-Quota-Window", "24h")
	h.Set("Set-Cookie", "session=secret")
	h.Set("Authorization", "Bearer leaked")
	h.Set("X-Auth-Rate-Limit", "should-be-redacted")
	h.Set("X-Session-Usage", "should-be-redacted")
	h.Set("Content-Type", "application/json")
	h.Set("X-Request-Id", "req-1")
	return h
}

func TestExtractGrokObservationHeaders_KeepsQuotaHeadersAndRedactsCredentials(t *testing.T) {
	got := extractGrokObservationHeaders(grokObservationTestHeaders())

	require.Equal(t, "8300", got["x-ratelimit-limit-requests"])
	require.Equal(t, "52468419", got["x-ratelimit-remaining-tokens"])
	require.Equal(t, "60", got["x-ratelimit-reset-tokens"])
	require.Equal(t, "12", got["retry-after"])
	require.Equal(t, "24h", got["x-xai-quota-window"], "non-standard quota header kept")
	for _, banned := range []string{"set-cookie", "authorization", "x-auth-rate-limit", "x-session-usage", "content-type", "x-request-id"} {
		require.NotContains(t, got, banned)
	}
	for k := range got {
		require.Equal(t, strings.ToLower(k), k, "keys are lowercased")
	}
}

func TestExtractGrokObservationHeaders_TruncatesAndCaps(t *testing.T) {
	h := http.Header{}
	h.Set("x-ratelimit-policy", strings.Repeat("a", 1000))
	for i := 0; i < 100; i++ {
		h.Set(fmt.Sprintf("x-quota-%03d", i), "1")
	}
	got := extractGrokObservationHeaders(h)
	require.LessOrEqual(t, len(got), grokObservationMaxHeaders)
	require.Empty(t, extractGrokObservationHeaders(nil))

	single := extractGrokObservationHeaders(http.Header{"X-Ratelimit-Policy": {strings.Repeat("a", 1000)}})
	require.Len(t, single["x-ratelimit-policy"], grokObservationMaxHeaderValueLen)
}

func TestExtractGrokObservationMessage(t *testing.T) {
	require.Equal(t, "", extractGrokObservationMessage(nil))
	require.Equal(t, "slow down", extractGrokObservationMessage([]byte(`{"error":{"message":"slow down","code":"rate_limit"}}`)))
	require.Equal(t, "Content violates usage guidelines.", extractGrokObservationMessage([]byte(`{"code":"permission-denied","error":"Content violates usage guidelines. "}`)))
	require.Equal(t, "upstream exploded", extractGrokObservationMessage([]byte("  upstream exploded \n")))
	long := extractGrokObservationMessage([]byte(strings.Repeat("错", 1000)))
	require.Equal(t, grokObservationMaxMessageLen, len([]rune(long)))
}

func TestBuildGrokQuotaObservation_FromHeaders(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.FixedZone("CST", 8*3600))
	account := &Account{ID: 7, Extra: map[string]any{
		grokQuotaSnapshotExtraKey: map[string]any{"plan_from_45_responses": "supergrok_heavy"},
	}}
	obs, ok := buildGrokQuotaObservation(grokQuotaObservationInput{
		Account: account, Model: "grok-4.7", Source: GrokQuotaObservationSourceError,
		StatusCode: http.StatusTooManyRequests, Headers: grokObservationTestHeaders(),
		Body: []byte(`{"error":{"message":"rate limited"}}`),
	}, now)
	require.True(t, ok)
	require.Equal(t, int64(7), obs.AccountID)
	require.Equal(t, now.UTC(), obs.ObservedAt)
	require.Equal(t, http.StatusTooManyRequests, obs.StatusCode)
	require.Equal(t, int64(8300), *obs.RequestsLimit)
	require.Equal(t, int64(8291), *obs.RequestsRemaining)
	require.Equal(t, int64(53000000), *obs.TokensLimit)
	require.Equal(t, int64(52468419), *obs.TokensRemaining)
	require.Empty(t, obs.RequestID, "request_id 由钩子填充，纯构建不臆造")
	require.Equal(t, "supergrok_heavy", obs.Plan, "falls back to the plan stored on the account")
	require.Equal(t, "rate limited", obs.Message)
	require.Equal(t, GrokQuotaObservationSourceError, obs.Source)
	require.NotEmpty(t, obs.Model)
}

func TestBuildGrokQuotaObservation_ErrorWithoutHeaders(t *testing.T) {
	obs, ok := buildGrokQuotaObservation(grokQuotaObservationInput{
		Account: &Account{ID: 3}, Source: GrokQuotaObservationSourceError, StatusCode: http.StatusBadGateway,
		Body: []byte("bad gateway"),
	}, time.Now())
	require.True(t, ok)
	require.Nil(t, obs.RequestsLimit)
	require.Nil(t, obs.TokensRemaining)
	require.Empty(t, obs.Headers)
	require.Equal(t, "", obs.Model)
	require.Equal(t, "bad gateway", obs.Message)
}

func TestBuildGrokQuotaObservation_CopiesSnapshotValues(t *testing.T) {
	limit, remaining := int64(100), int64(40)
	snapshot := &xai.QuotaSnapshot{
		Model:            "grok-4.5",
		SubscriptionTier: "supergrok",
		Requests:         &xai.QuotaWindow{Limit: &limit, Remaining: &remaining},
	}
	obs, ok := buildGrokQuotaObservation(grokQuotaObservationInput{
		Account: &Account{ID: 1}, Model: "ignored", Source: GrokQuotaObservationSourceResponse,
		StatusCode: http.StatusOK, Snapshot: snapshot,
	}, time.Now())
	require.True(t, ok)
	require.Equal(t, "grok-4.5", obs.Model, "snapshot model wins")
	require.Equal(t, "supergrok", obs.Plan)

	*snapshot.Requests.Remaining = 0 // 快照随后被原地改写，观测不能跟着变
	require.Equal(t, int64(40), *obs.RequestsRemaining)
}

func TestBuildGrokQuotaObservation_RejectsMissingAccount(t *testing.T) {
	_, ok := buildGrokQuotaObservation(grokQuotaObservationInput{Source: GrokQuotaObservationSourceError}, time.Now())
	require.False(t, ok)
	_, ok = buildGrokQuotaObservation(grokQuotaObservationInput{Account: &Account{}}, time.Now())
	require.False(t, ok)
}

// -----------------------------------------------------------------------------
// request_id：与 usage_logs.request_id 同口径
// -----------------------------------------------------------------------------

func TestGrokObservationRequestID_MatchesUsageLogKey(t *testing.T) {
	upstream := http.Header{"X-Request-Id": {"xai-req-1"}}
	clientCtx := context.WithValue(context.Background(), ctxkey.ClientRequestID, "cli-9")
	localCtx := context.WithValue(context.Background(), ctxkey.RequestID, "loc-7")

	require.Equal(t, "client:cli-9", grokObservationRequestID(clientCtx, upstream))
	require.Equal(t, "local:loc-7", grokObservationRequestID(localCtx, upstream))
	require.Equal(t, "xai-req-1", grokObservationRequestID(context.Background(), upstream))
	require.Equal(t, "xai-alt", grokObservationRequestID(context.Background(), http.Header{"Xai-Request-Id": {"xai-alt"}}))
	require.Empty(t, grokObservationRequestID(context.Background(), nil), "无任何 ID 时不生成随机值")
	for _, ctx := range []context.Context{clientCtx, localCtx, context.Background()} {
		require.Equal(t, resolveUsageBillingRequestID(ctx, "xai-req-1"), grokObservationRequestID(ctx, upstream))
	}
}

func TestBuildGrokQuotaObservation_CarriesRequestID(t *testing.T) {
	obs, ok := buildGrokQuotaObservation(grokQuotaObservationInput{
		Account: &Account{ID: 4}, Source: GrokQuotaObservationSourceResponse,
		StatusCode: http.StatusOK, RequestID: " client:abc ",
	}, time.Now())
	require.True(t, ok)
	require.Equal(t, "client:abc", obs.RequestID)
}

func TestObserveGrokQuota_HookFillsRequestIDFromContext(t *testing.T) {
	svc := &OpenAIGatewayService{grokQuotaObserver: NewGrokQuotaObserver(nil)}
	ctx := context.WithValue(context.Background(), ctxkey.ClientRequestID, "cli-42")

	svc.observeGrokQuota(ctx, grokQuotaObservationInput{
		Account: &Account{ID: 8}, Source: GrokQuotaObservationSourceResponse, StatusCode: http.StatusOK,
		Headers: http.Header{"X-Request-Id": {"xai-req-2"}},
	})

	obs := <-svc.grokQuotaObserver.queue
	require.Equal(t, "client:cli-42", obs.RequestID)
}
