//go:build unit

package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// ============================================================================
// 脱敏规则：每类至少一个用例
// ============================================================================

func TestOpsUpstreamBodyRedactsTextRules(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		secret string
		keep   string
	}{
		{"bearer", "auth failed: Bearer abcDEF123.tok-en_value", "abcDEF123", "auth failed"},
		{"sk key", "invalid key sk-proj-AbC123xyz456 supplied", "AbC123xyz456", "supplied"},
		{"xai key", "key xai-9f8e7d6c5b4a3210ZZ rejected", "9f8e7d6c5b4a3210ZZ", "rejected"},
		{"google key", "bad AIzaSyA1234567890abcdefghijklmnopqrstuvw end", "AIzaSyA1234567890", "end"},
		{"jwt", "token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.c2lnbmF0dXJl expired", "eyJzdWIiOiIxMjM0In0", "expired"},
		{"email", "account alice.smith@example.com is suspended", "alice.smith", "@example.com"},
		{"hex", "trace 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08 done", "9f86d081884c7d65", "done"},
		{"base64", "blob QWxhZGRpbjpvcGVuIHNlc2FtZQ9876543210abcdefGHIJKLmnop== end", "QWxhZGRpbjpvcGVu", "end"},
		{"url token", "see https://h.example/p?access_token=s3cr3tValue&x=1", "s3cr3tValue", "x=1"},
		{"url key", "GET /v1/models?key=AbcSecret42 failed", "AbcSecret42", "failed"},
		{"kv password", "password=hunter2 rejected", "hunter2", "rejected"},
		{"kv cookie", "cookie: sid=deadbeefcafe; path=/", "sid=deadbeefcafe", "path=/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := sanitizeOpsUpstreamResponseBody(tc.raw)
			require.NotContains(t, out, tc.secret)
			require.Contains(t, out, tc.keep)
		})
	}
}

func TestOpsUpstreamBodyRedactsJSONKeys(t *testing.T) {
	raw := `{"error":{"message":"denied for bob@corp.io","type":"forbidden"},` +
		`"access_token":"t1","client_secret":"s1","x_api_key":"k1","password":"p1",` +
		`"Authorization":"Basic YWxhZGRpbg","set-cookie":"c1","max_tokens":4096}`
	out := sanitizeOpsUpstreamResponseBody(raw)
	for _, secret := range []string{`"t1"`, `"s1"`, `"k1"`, `"p1"`, "YWxhZGRpbg", `"c1"`, "bob@"} {
		require.NotContains(t, out, secret)
	}
	require.Contains(t, out, `"max_tokens":4096`, "计数字段不是凭据，必须保留")
	require.Contains(t, out, "b***@corp.io")
	require.Contains(t, out, `"type":"forbidden"`)
}

func TestOpsUpstreamBodyKeepsBenignText(t *testing.T) {
	raw := "max_tokens: must be <= 4096; request id 550e8400-e29b-41d4-a716-446655440000; xai-request-id missing"
	require.Equal(t, raw, sanitizeOpsUpstreamResponseBody(raw))
}

// ============================================================================
// 截断：字节上限、多字节字符边界、幂等
// ============================================================================

func TestOpsUpstreamBodyTruncatesOnRuneBoundary(t *testing.T) {
	raw := "a" + strings.Repeat("拒", 1000) // 3001 字节，截断点落在多字节字符中间
	out := sanitizeOpsUpstreamResponseBody(raw)
	require.LessOrEqual(t, len(out), OpsUpstreamBodySnippetMaxBytes)
	require.True(t, utf8.ValidString(out))
	require.True(t, strings.HasSuffix(out, opsUpstreamBodyTruncatedMarker))
	require.Equal(t, out, sanitizeOpsUpstreamResponseBody(out), "二次处理必须幂等")
}

func TestOpsUpstreamBodyShortBodyUnchanged(t *testing.T) {
	require.Equal(t, "plain upstream failure", sanitizeOpsUpstreamResponseBody("  plain upstream failure \n"))
	require.Empty(t, sanitizeOpsUpstreamResponseBody("   "))
}

// ============================================================================
// 二进制 / 非 UTF-8
// ============================================================================

func TestOpsUpstreamBodyBinaryIsOmitted(t *testing.T) {
	raw := string([]byte{0x1f, 0x8b, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff, 0x03})
	out := sanitizeOpsUpstreamResponseBody(raw)
	require.Equal(t, "[binary body omitted, 10 bytes]", out)
	require.NotContains(t, out, "\x00")
}

func TestOpsUpstreamBodyInvalidUTF8IsRepaired(t *testing.T) {
	raw := "forbidden: team quota \xff\xfe exceeded for this account"
	out := sanitizeOpsUpstreamResponseBody(raw)
	require.True(t, utf8.ValidString(out))
	require.Contains(t, out, "exceeded for this account")
	require.Contains(t, out, "�")
}

func TestSanitizeOpsUpstreamErrorsStoresBoundedRedactedBody(t *testing.T) {
	entry := &OpsInsertErrorLogInput{UpstreamErrors: []*OpsUpstreamErrorEvent{{
		UpstreamStatusCode:   403,
		UpstreamResponseBody: "denied Bearer abcdefghijk " + strings.Repeat("x", 5000),
		Detail:               "contact ops@example.com\x00",
	}}}
	require.NoError(t, SanitizeOpsUpstreamErrorsForQueue(entry))
	events, err := ParseOpsUpstreamErrors(*entry.UpstreamErrorsJSON)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.LessOrEqual(t, len(events[0].UpstreamResponseBody), OpsUpstreamBodySnippetMaxBytes)
	require.NotContains(t, events[0].UpstreamResponseBody, "abcdefghijk")
	require.NotContains(t, events[0].Detail, "\x00")
	require.NotContains(t, events[0].Detail, "ops@")
}

// ============================================================================
// 入口：appendOpsUpstreamError 统一加工；Grok 403 事件带响应体
// ============================================================================

func TestAppendOpsUpstreamErrorSanitizesBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		UpstreamStatusCode:   401,
		UpstreamResponseBody: `{"error":"bad key sk-live-Abc123456789","api_key":"raw"}`,
	})
	raw, ok := c.Get(OpsUpstreamErrorsKey)
	require.True(t, ok)
	events := raw.([]*OpsUpstreamErrorEvent)
	require.Len(t, events, 1)
	require.NotContains(t, events[0].UpstreamResponseBody, "Abc123456789")
	require.NotContains(t, events[0].UpstreamResponseBody, `"raw"`)
	require.Contains(t, events[0].UpstreamResponseBody, "bad key")
}

func TestForwardGrokResponses403RecordsResponseBody(t *testing.T) {
	body := `<html><body>Access denied: team 1234 is not permitted to use this endpoint. Contact admin@x.ai</body></html>`
	resp := &http.Response{
		StatusCode: http.StatusForbidden,
		Header:     http.Header{"Content-Type": []string{"text/html"}, "Xai-Request-Id": []string{"xai-req-403"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
	f := newGrokRejectionFixture(t, 47199, false, resp)

	failoverErr := f.forward(t, false)
	require.Equal(t, http.StatusForbidden, failoverErr.StatusCode)
	require.Equal(t, body, string(failoverErr.ResponseBody), "body 只读一次，failover 仍拿到原文")

	events := f.upstreamEvents(t)
	require.Len(t, events, 1)
	ev := events[0]
	require.Equal(t, http.StatusForbidden, ev.UpstreamStatusCode)
	require.Equal(t, "xai-req-403", ev.UpstreamRequestID)
	require.Contains(t, ev.UpstreamResponseBody, "Access denied: team 1234 is not permitted to use this endpoint")
	require.Contains(t, ev.UpstreamResponseBody, "a***@x.ai")
	require.NotContains(t, ev.UpstreamResponseBody, "admin@")
}
