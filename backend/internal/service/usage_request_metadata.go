package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const (
	// DefaultUsageRequestMetadataRetentionDays is the default rolling retention window
	// for rows stored in usage_request_metadata.
	DefaultUsageRequestMetadataRetentionDays = 7

	// UsageRequestMetadataPromptPreviewMaxRunes is the maximum UTF-8 rune length of prompt_preview.
	UsageRequestMetadataPromptPreviewMaxRunes = 500

	usageRequestMetadataMaxRequestIDLen         = 128
	usageRequestMetadataMaxCompactModeLen       = 32
	usageRequestMetadataMaxCompactSessionKeyLen = 128
	usageRequestMetadataMaxParseBytes           = 8 * 1024 * 1024 // 8 MiB safety cap

	// CompactModeEndpoint marks requests sent directly to /responses/compact.
	CompactModeEndpoint = "endpoint"
	// CompactModeBodySignal marks requests promoted or executed via body compaction trigger.
	CompactModeBodySignal = "body_signal"
)

// UsageRequestMetadata stores structured per-request metadata and remote compaction
// signals associated 1:1 with a usage_logs row in the independent usage_request_metadata table.
type UsageRequestMetadata struct {
	UsageLogID              int64
	RequestID               string
	IsCompact               bool
	CompactMode             string
	CompactSessionKey       string
	PreCompactContextBytes  int
	PostCompactContextBytes int
	MessageCount            int
	SystemChars             int
	ToolsCount              int
	ToolsChars              int
	RequestBodyBytes        int
	PromptPreview           string
	CreatedAt               time.Time
}

// UsageRequestMetadataReader is an optional extension interface on UsageLogRepository
// used to batch-load usage_request_metadata for admin usage list responses.
type UsageRequestMetadataReader interface {
	GetRequestMetadataByUsageLogIDs(ctx context.Context, usageLogIDs []int64) (map[int64]*UsageRequestMetadata, error)
}

// UsageRequestMetadataCleanupStore is an optional extension interface on UsageCleanupRepository
// used by the background retention worker to delete expired metadata in bounded batches.
type UsageRequestMetadataCleanupStore interface {
	DeleteExpiredUsageRequestMetadataBatch(ctx context.Context, cutoff time.Time, limit int) (int64, error)
}

// Clone returns a shallow copy of the metadata struct, or nil if m is nil.
func (m *UsageRequestMetadata) Clone() *UsageRequestMetadata {
	if m == nil {
		return nil
	}
	cp := *m
	return &cp
}

func prepareUsageLogRequestMetadata(meta *UsageRequestMetadata, requestID string) *UsageRequestMetadata {
	if meta == nil {
		return nil
	}
	cp := meta.Clone()
	if strings.TrimSpace(cp.RequestID) == "" && strings.TrimSpace(requestID) != "" {
		cp.RequestID = strings.TrimSpace(requestID)
	}
	cp.Normalize()
	return cp
}

// Normalize clamps negative counters, trims/truncates string columns to schema limits,
// and ensures PromptPreview is valid UTF-8 with at most 500 runes.
func (m *UsageRequestMetadata) Normalize() {
	if m == nil {
		return
	}
	m.RequestID = truncateUTF8Runes(strings.TrimSpace(m.RequestID), usageRequestMetadataMaxRequestIDLen)
	m.CompactMode = truncateUTF8Runes(strings.TrimSpace(m.CompactMode), usageRequestMetadataMaxCompactModeLen)
	m.CompactSessionKey = truncateSessionKey(strings.TrimSpace(m.CompactSessionKey), usageRequestMetadataMaxCompactSessionKeyLen)
	m.PromptPreview = TruncatePromptPreview(m.PromptPreview, UsageRequestMetadataPromptPreviewMaxRunes)
	if m.PreCompactContextBytes < 0 {
		m.PreCompactContextBytes = 0
	}
	if m.PostCompactContextBytes < 0 {
		m.PostCompactContextBytes = 0
	}
	if m.MessageCount < 0 {
		m.MessageCount = 0
	}
	if m.SystemChars < 0 {
		m.SystemChars = 0
	}
	if m.ToolsCount < 0 {
		m.ToolsCount = 0
	}
	if m.ToolsChars < 0 {
		m.ToolsChars = 0
	}
	if m.RequestBodyBytes < 0 {
		m.RequestBodyBytes = 0
	}
}

// ExtractUsageRequestMetadata extracts structured request metadata and a safely
// truncated prompt preview from a raw gateway request body.
//
// Supported payload shapes:
//   - OpenAI Responses API (`input`, `instructions`, `tools`)
//   - OpenAI Chat Completions API (`messages`, `tools` / `functions`)
//   - Anthropic Messages API (`messages`, `system`, `tools`)
//   - Gemini API (`contents`, `systemInstruction` / `system_instruction`, `tools`)
//
// Invalid, non-JSON, empty, or oversized bodies are handled safely without panicking.
func ExtractUsageRequestMetadata(body []byte) *UsageRequestMetadata {
	meta := &UsageRequestMetadata{
		RequestBodyBytes: len(body),
	}
	if len(body) == 0 || len(body) > usageRequestMetadataMaxParseBytes {
		return meta
	}
	if !gjson.ValidBytes(body) {
		return meta
	}
	root := gjson.ParseBytes(body)
	if !root.IsObject() {
		return meta
	}

	var lastUserText string
	var firstReadableText string
	recordCandidate := func(isUser bool, text string) {
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			return
		}
		if firstReadableText == "" {
			firstReadableText = trimmed
		}
		if isUser {
			lastUserText = trimmed
		}
	}

	// 1. System / instructions character count across all protocols.
	if inst := root.Get("instructions"); inst.Exists() {
		meta.SystemChars += extractTextRuneCount(inst)
	}
	if sys := root.Get("system"); sys.Exists() {
		meta.SystemChars += extractTextRuneCount(sys)
	}
	if sysInst := root.Get("systemInstruction"); sysInst.Exists() {
		meta.SystemChars += extractGeminiPartsRuneCount(sysInst)
	} else if sysInstSnake := root.Get("system_instruction"); sysInstSnake.Exists() {
		meta.SystemChars += extractGeminiPartsRuneCount(sysInstSnake)
	}

	// 2. Messages / input / contents.
	switch {
	case root.Get("messages").IsArray():
		messages := root.Get("messages")
		messages.ForEach(func(_, item gjson.Result) bool {
			meta.MessageCount++
			role := strings.ToLower(strings.TrimSpace(item.Get("role").String()))
			text := extractMessageContentText(item)
			if role == "system" || role == "developer" {
				meta.SystemChars += utf8.RuneCountInString(text)
			}
			recordCandidate(role == "user", text)
			return true
		})

	case root.Get("input").Exists():
		input := root.Get("input")
		switch {
		case input.Type == gjson.String:
			meta.MessageCount = 1
			recordCandidate(true, input.String())
		case input.IsArray():
			input.ForEach(func(_, item gjson.Result) bool {
				meta.MessageCount++
				if item.Type == gjson.String {
					recordCandidate(true, item.String())
					return true
				}
				role := strings.ToLower(strings.TrimSpace(item.Get("role").String()))
				text := extractMessageContentText(item)
				if role == "system" || role == "developer" {
					meta.SystemChars += utf8.RuneCountInString(text)
				}
				recordCandidate(role == "user", text)
				return true
			})
		case input.IsObject():
			meta.MessageCount = 1
			role := strings.ToLower(strings.TrimSpace(input.Get("role").String()))
			text := extractMessageContentText(input)
			if role == "system" || role == "developer" {
				meta.SystemChars += utf8.RuneCountInString(text)
			}
			recordCandidate(role == "user" || role == "", text)
		}

	case root.Get("contents").IsArray():
		contents := root.Get("contents")
		contents.ForEach(func(_, item gjson.Result) bool {
			meta.MessageCount++
			if item.Type == gjson.String {
				recordCandidate(true, item.String())
				return true
			}
			role := strings.ToLower(strings.TrimSpace(item.Get("role").String()))
			text := extractGeminiPartsText(item)
			if text == "" {
				text = extractMessageContentText(item)
			}
			// Gemini omits role on single-turn user content; treat empty role as user.
			recordCandidate(role == "" || role == "user", text)
			return true
		})

	case root.Get("prompt").Type == gjson.String:
		promptText := root.Get("prompt").String()
		if strings.TrimSpace(promptText) != "" {
			meta.MessageCount = 1
			recordCandidate(true, promptText)
		}
	}

	// 3. Tools count & character length.
	if tools := root.Get("tools"); tools.IsArray() {
		meta.ToolsChars = utf8.RuneCountInString(tools.Raw)
		tools.ForEach(func(_, tool gjson.Result) bool {
			if decls := tool.Get("functionDeclarations"); decls.IsArray() {
				meta.ToolsCount += len(decls.Array())
				return true
			}
			if decls := tool.Get("function_declarations"); decls.IsArray() {
				meta.ToolsCount += len(decls.Array())
				return true
			}
			meta.ToolsCount++
			return true
		})
	} else if functions := root.Get("functions"); functions.IsArray() {
		meta.ToolsChars = utf8.RuneCountInString(functions.Raw)
		meta.ToolsCount = len(functions.Array())
	}

	// 4. Prompt preview: prefer last user message, fall back to first readable input.
	previewSource := lastUserText
	if previewSource == "" {
		previewSource = firstReadableText
	}
	meta.PromptPreview = TruncatePromptPreview(previewSource, UsageRequestMetadataPromptPreviewMaxRunes)
	return meta
}

// ResolveCompactSessionKey selects the session key for a remote compaction request:
// explicit session_id takes precedence, falling back to prompt_cache_key.
// Overlong values are safely shortened to fit VARCHAR(128) while retaining uniqueness.
func ResolveCompactSessionKey(explicitSessionID, promptCacheKey string) string {
	key := strings.TrimSpace(explicitSessionID)
	if key == "" {
		key = strings.TrimSpace(promptCacheKey)
	}
	if key == "" {
		return ""
	}
	return truncateSessionKey(key, usageRequestMetadataMaxCompactSessionKeyLen)
}

// TruncatePromptPreview collapses runs of whitespace into single spaces, trims
// surrounding whitespace, and truncates the result to at most maxRunes valid UTF-8 runes.
func TruncatePromptPreview(text string, maxRunes int) string {
	if maxRunes <= 0 || text == "" {
		return ""
	}
	var b strings.Builder
	// Preallocate conservatively up to a bounded size to avoid oversized allocations.
	est := len(text)
	if est > maxRunes*4 {
		est = maxRunes * 4
	}
	b.Grow(est)

	runeCount := 0
	pendingSpace := false
	hasOutput := false

	for _, r := range text {
		if r == utf8.RuneError {
			continue
		}
		if unicode.IsSpace(r) {
			if hasOutput {
				pendingSpace = true
			}
			continue
		}
		if pendingSpace {
			if runeCount >= maxRunes {
				break
			}
			_ = b.WriteByte(' ')
			runeCount++
			pendingSpace = false
		}
		if runeCount >= maxRunes {
			break
		}
		_, _ = b.WriteRune(r)
		runeCount++
		hasOutput = true
	}
	return b.String()
}

func truncateUTF8Runes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for idx := range s {
		if count == maxRunes {
			return s[:idx]
		}
		count++
	}
	return s
}

func truncateSessionKey(key string, maxRunes int) string {
	if key == "" || maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(key) <= maxRunes {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	digest := hex.EncodeToString(sum[:8]) // 16 hex chars
	prefixMax := maxRunes - 1 - len(digest)
	if prefixMax <= 0 {
		return digest[:min(len(digest), maxRunes)]
	}
	return truncateUTF8Runes(key, prefixMax) + ":" + digest
}

func extractPartsRuneCount(parts gjson.Result) int {
	if !parts.IsArray() {
		return 0
	}
	total := 0
	parts.ForEach(func(_, part gjson.Result) bool {
		if t := part.Get("text"); t.Type == gjson.String {
			total += utf8.RuneCountInString(t.String())
		}
		return true
	})
	return total
}

func extractTextRuneCount(v gjson.Result) int {
	if !v.Exists() {
		return 0
	}
	switch {
	case v.Type == gjson.String:
		return utf8.RuneCountInString(v.String())
	case v.IsArray():
		total := 0
		v.ForEach(func(_, part gjson.Result) bool {
			if part.Type == gjson.String {
				total += utf8.RuneCountInString(part.String())
				return true
			}
			if t := part.Get("text"); t.Type == gjson.String {
				total += utf8.RuneCountInString(t.String())
			} else if t := part.Get("content"); t.Type == gjson.String {
				total += utf8.RuneCountInString(t.String())
			}
			return true
		})
		return total
	case v.IsObject():
		if t := v.Get("text"); t.Type == gjson.String {
			return utf8.RuneCountInString(t.String())
		}
		if parts := v.Get("parts"); parts.IsArray() {
			return extractPartsRuneCount(parts)
		}
		return 0
	default:
		return 0
	}
}

func extractGeminiPartsRuneCount(v gjson.Result) int {
	if !v.Exists() {
		return 0
	}
	switch {
	case v.Type == gjson.String:
		return utf8.RuneCountInString(v.String())
	case v.IsObject():
		if parts := v.Get("parts"); parts.IsArray() {
			return extractPartsRuneCount(parts)
		}
		if t := v.Get("text"); t.Type == gjson.String {
			return utf8.RuneCountInString(t.String())
		}
		return 0
	case v.IsArray():
		total := 0
		v.ForEach(func(_, part gjson.Result) bool {
			if part.Type == gjson.String {
				total += utf8.RuneCountInString(part.String())
				return true
			}
			if t := part.Get("text"); t.Type == gjson.String {
				total += utf8.RuneCountInString(t.String())
			}
			return true
		})
		return total
	default:
		return 0
	}
}

func extractGeminiPartsText(v gjson.Result) string {
	parts := v.Get("parts")
	if !parts.IsArray() {
		return ""
	}
	var segments []string
	parts.ForEach(func(_, part gjson.Result) bool {
		if t := part.Get("text"); t.Type == gjson.String {
			if trimmed := strings.TrimSpace(t.String()); trimmed != "" {
				segments = append(segments, trimmed)
			}
		}
		return true
	})
	return strings.Join(segments, " ")
}

func extractMessageContentText(item gjson.Result) string {
	if item.Type == gjson.String {
		return item.String()
	}
	content := item.Get("content")
	if content.Exists() {
		switch {
		case content.Type == gjson.String:
			return content.String()
		case content.IsArray():
			var segments []string
			content.ForEach(func(_, part gjson.Result) bool {
				if part.Type == gjson.String {
					if trimmed := strings.TrimSpace(part.String()); trimmed != "" {
						segments = append(segments, trimmed)
					}
					return true
				}
				if t := part.Get("text"); t.Type == gjson.String {
					if trimmed := strings.TrimSpace(t.String()); trimmed != "" {
						segments = append(segments, trimmed)
					}
					return true
				}
				if t := part.Get("input_text"); t.Type == gjson.String {
					if trimmed := strings.TrimSpace(t.String()); trimmed != "" {
						segments = append(segments, trimmed)
					}
					return true
				}
				if t := part.Get("content"); t.Type == gjson.String {
					if trimmed := strings.TrimSpace(t.String()); trimmed != "" {
						segments = append(segments, trimmed)
					}
				}
				return true
			})
			if len(segments) > 0 {
				return strings.Join(segments, " ")
			}
		}
	}
	if t := item.Get("text"); t.Type == gjson.String {
		return t.String()
	}
	if t := item.Get("output"); t.Type == gjson.String {
		return t.String()
	}
	return ""
}
