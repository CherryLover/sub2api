package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ============================================================================
// 上游错误响应体摘要
// ----------------------------------------------------------------------------
// 上游拒绝的真实原因（如 xAI 403 的原文）往往只在响应体里。这里把调用方已经
// 读到的 body 字节加工成可安全落库的摘要，流水线是单向的：
//
//	原始字节 → 二进制拦截 → UTF-8 修复 → 脱敏 → 截断（≤ 2KB）
//
// 先脱敏后截断：反过来可能把密钥截成半截，从而漏过正则。
// 整条流水线幂等：输出再喂一次得到同样结果，因此 append 入口与落库前
// 各跑一遍也不会叠加截断标记。
// ============================================================================

// OpsUpstreamBodySnippetMaxBytes 是单条上游错误事件中响应体摘要的字节上限（含截断标记）。
const OpsUpstreamBodySnippetMaxBytes = 2048

const (
	opsUpstreamBodyTruncatedMarker = "...[truncated]"
	opsUpstreamRedacted            = "[REDACTED]"
	opsUpstreamRedactMaxDepth      = 32
)

// sanitizeOpsUpstreamResponseBody 是 OpsUpstreamErrorEvent.UpstreamResponseBody 的统一入口。
func sanitizeOpsUpstreamResponseBody(raw string) string {
	text, ok := opsUpstreamBodyText([]byte(raw))
	if !ok {
		return text
	}
	return truncateOpsUpstreamBody(redactOpsUpstreamBody(text), OpsUpstreamBodySnippetMaxBytes)
}

// sanitizeOpsUpstreamDetail 只脱敏不改长度上限，供 Detail（历史上存整段响应体）落库前使用。
func sanitizeOpsUpstreamDetail(raw string) string {
	text, ok := opsUpstreamBodyText([]byte(raw))
	if !ok {
		return text
	}
	return redactOpsUpstreamBody(text)
}

// ----------------------------------------------------------------------------
// 字节 → 文本
// ----------------------------------------------------------------------------

// opsUpstreamBodyText 把原始字节变成可落库文本；二进制内容返回占位说明与 false。
func opsUpstreamBodyText(body []byte) (string, bool) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return "", false
	}
	if looksLikeBinaryBody(trimmed) {
		return fmt.Sprintf("[binary body omitted, %d bytes]", len(trimmed)), false
	}
	return strings.ToValidUTF8(string(trimmed), "�"), true
}

// looksLikeBinaryBody：含 NUL（jsonb 无法存 \u0000）或非法 UTF-8 / 控制字符超过 10% 视为二进制。
func looksLikeBinaryBody(b []byte) bool {
	if bytes.IndexByte(b, 0) >= 0 {
		return true
	}
	bad, total := 0, 0
	for i := 0; i < len(b); total++ {
		r, size := utf8.DecodeRune(b[i:])
		if (r == utf8.RuneError && size <= 1) || isBinaryControlRune(r) {
			bad++
		}
		i += size
	}
	return bad*10 > total
}

func isBinaryControlRune(r rune) bool {
	if r == '\n' || r == '\r' || r == '\t' {
		return false
	}
	return unicode.IsControl(r)
}

// truncateOpsUpstreamBody 在 UTF-8 字符边界截断，结果（含标记）不超过 maxBytes。
func truncateOpsUpstreamBody(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	keep := maxBytes - len(opsUpstreamBodyTruncatedMarker)
	if keep <= 0 {
		return ""
	}
	for keep > 0 && !utf8.RuneStart(text[keep]) {
		keep--
	}
	return text[:keep] + opsUpstreamBodyTruncatedMarker
}

// ----------------------------------------------------------------------------
// 脱敏：JSON 走结构化（敏感 key 整值替换 + 字符串叶子走文本规则），其余走文本规则
// ----------------------------------------------------------------------------

func redactOpsUpstreamBody(text string) string {
	if redacted, ok := redactOpsUpstreamJSON(text); ok {
		return redacted
	}
	return redactOpsUpstreamText(text)
}

func redactOpsUpstreamJSON(text string) (string, bool) {
	if !json.Valid([]byte(text)) {
		return "", false
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", false
	}
	out, err := marshalOpenAIUpstreamJSON(redactOpsUpstreamJSONValue(v, 0))
	if err != nil {
		return "", false
	}
	return string(out), true
}

func redactOpsUpstreamJSONValue(v any, depth int) any {
	if depth > opsUpstreamRedactMaxDepth {
		return "[depth limit]"
	}
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			if isOpsUpstreamSensitiveKey(k) {
				out[k] = opsUpstreamRedacted
				continue
			}
			out[k] = redactOpsUpstreamJSONValue(vv, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = redactOpsUpstreamJSONValue(vv, depth+1)
		}
		return out
	case string:
		return redactOpsUpstreamText(t)
	default:
		return v
	}
}

// isOpsUpstreamSensitiveKey 在 isSensitiveKey 之上补齐 key / authorization 子串。
// isSensitiveKey 已白名单放行 max_tokens 等计数字段，它们也不含这两个子串。
func isOpsUpstreamSensitiveKey(key string) bool {
	if isSensitiveKey(key) {
		return true
	}
	k := strings.ToLower(key)
	return strings.Contains(k, "key") || strings.Contains(k, "authorization")
}

// ----------------------------------------------------------------------------
// 文本规则（顺序有意义：先结构明确的，最后才是启发式的长串）
// ----------------------------------------------------------------------------

type opsUpstreamRedactRule struct {
	re      *regexp.Regexp
	replace func(match string) string
}

var opsUpstreamRedactRules = []opsUpstreamRedactRule{
	// URL 查询参数：?access_token=xxx / &key=xxx / &X-Amz-Signature=xxx
	{regexp.MustCompile(`(?i)([?&][a-z0-9_.\-]*(?:token|key|secret|signature|sig|auth|password|code)[a-z0-9_.\-]*=)[^&\s"'#<>]+`), redactKeepGroup(`(?i)^([?&][^=]+=)`)},
	// Authorization: Bearer xxx
	{regexp.MustCompile(`(?i)\bbearer\s+[a-z0-9._~+/=\-]+`), constRedact("Bearer " + opsUpstreamRedacted)},
	// JWT：三段 base64url，首段恒以 eyJ 开头
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{4,}\.[A-Za-z0-9_\-]{4,}\.[A-Za-z0-9_\-]*`), constRedact("[REDACTED_JWT]")},
	// sk-/xai-/pk-/rk- 形态的 API key（要求含数字，避免误伤 xai-request-id 之类的词）
	{regexp.MustCompile(`\b(?:sk|xai|pk|rk)-[A-Za-z0-9_\-]{8,}`), redactIfHasDigit("[REDACTED_KEY]")},
	// Google API key
	{regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{35}`), constRedact("[REDACTED_KEY]")},
	// key=value / key: value / "key":"value" 形态的凭据
	{opsUpstreamCredentialPairPattern, redactCredentialPair},
	// email：保留首字符与域名
	{regexp.MustCompile(`([A-Za-z0-9._%+\-])[A-Za-z0-9._%+\-]*@([A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)+)`), maskEmail},
	// 长串 hex / base64：高熵才算
	{regexp.MustCompile(`[A-Za-z0-9+/_\-]{32,}={0,2}`), redactHighEntropyBlob},
}

var (
	opsUpstreamCredentialPairPattern = regexp.MustCompile(`(?i)\b([a-z0-9_\-]*(?:token|secret|password|passwd|api[_\-]?key|authorization|cookie)[a-z0-9_\-]*)(["']?\s*[:=]\s*["']?)([^\s"'&,;}]+)`)
	opsUpstreamEmailPattern          = regexp.MustCompile(`^([A-Za-z0-9._%+\-])[A-Za-z0-9._%+\-]*@(.+)$`)
)

func redactOpsUpstreamText(text string) string {
	for _, rule := range opsUpstreamRedactRules {
		text = rule.re.ReplaceAllStringFunc(text, rule.replace)
	}
	return text
}

func constRedact(repl string) func(string) string {
	return func(string) string { return repl }
}

func redactKeepGroup(prefix string) func(string) string {
	re := regexp.MustCompile(prefix)
	return func(m string) string { return re.FindString(m) + opsUpstreamRedacted }
}

func redactIfHasDigit(repl string) func(string) string {
	return func(m string) string {
		if strings.IndexFunc(m, unicode.IsDigit) < 0 {
			return m
		}
		return repl
	}
}

// redactCredentialPair 只替换值；key 不敏感（如 max_tokens）时原样保留。
func redactCredentialPair(m string) string {
	sub := opsUpstreamCredentialPairPattern.FindStringSubmatch(m)
	if len(sub) != 4 || !isOpsUpstreamSensitiveKey(sub[1]) || sub[3] == opsUpstreamRedacted {
		return m
	}
	return sub[1] + sub[2] + opsUpstreamRedacted
}

func maskEmail(m string) string {
	sub := opsUpstreamEmailPattern.FindStringSubmatch(m)
	if len(sub) != 3 {
		return m
	}
	return sub[1] + "***@" + sub[2]
}

// redactHighEntropyBlob：≥32 位纯 hex 且字母数字混合，或 ≥40 位且大小写数字齐全，视为密钥/签名。
func redactHighEntropyBlob(m string) string {
	core := strings.TrimRight(m, "=")
	if isMixedHex(core) || (len(core) >= 40 && hasUpperLowerDigit(core)) {
		return "[REDACTED_BLOB]"
	}
	return m
}

func isMixedHex(s string) bool {
	hasDigit, hasAlpha := false, false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			hasDigit = true
		case (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F'):
			hasAlpha = true
		default:
			return false
		}
	}
	return hasDigit && hasAlpha
}

func hasUpperLowerDigit(s string) bool {
	return strings.IndexFunc(s, unicode.IsUpper) >= 0 &&
		strings.IndexFunc(s, unicode.IsLower) >= 0 &&
		strings.IndexFunc(s, unicode.IsDigit) >= 0
}
