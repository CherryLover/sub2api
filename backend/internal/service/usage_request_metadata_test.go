package service

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestExtractUsageRequestMetadata_OpenAIResponses(t *testing.T) {
	body := []byte(`{
		"model": "gpt-5.4",
		"instructions": "You are a helpful coding assistant.",
		"input": [
			{"role": "developer", "content": "Follow repo style."},
			{"role": "user", "content": [{"type": "input_text", "text": "First question"}]},
			{"role": "assistant", "content": "First answer"},
			{"role": "user", "content": [{"type": "input_text", "text": "  Last   user\n\tprompt  "}]}
		],
		"tools": [
			{"type": "function", "name": "read_file"},
			{"type": "web_search"}
		]
	}`)

	meta := ExtractUsageRequestMetadata(body)
	require.NotNil(t, meta)
	require.Equal(t, len(body), meta.RequestBodyBytes)
	require.Equal(t, 4, meta.MessageCount)
	require.Equal(t, utf8.RuneCountInString("You are a helpful coding assistant.")+utf8.RuneCountInString("Follow repo style."), meta.SystemChars)
	require.Equal(t, 2, meta.ToolsCount)
	require.Greater(t, meta.ToolsChars, 20)
	require.Equal(t, "Last user prompt", meta.PromptPreview)
	require.False(t, meta.IsCompact)
}

func TestExtractUsageRequestMetadata_OpenAIChatCompletions(t *testing.T) {
	body := []byte(`{
		"model": "gpt-4o",
		"messages": [
			{"role": "system", "content": "System prompt"},
			{"role": "user", "content": "Hello"},
			{"role": "assistant", "content": "Hi"},
			{"role": "user", "content": [{"type": "text", "text": "Explain"}, {"type": "text", "text": "Go generics"}]}
		],
		"tools": [
			{"type": "function", "function": {"name": "search"}}
		]
	}`)

	meta := ExtractUsageRequestMetadata(body)
	require.NotNil(t, meta)
	require.Equal(t, 4, meta.MessageCount)
	require.Equal(t, utf8.RuneCountInString("System prompt"), meta.SystemChars)
	require.Equal(t, 1, meta.ToolsCount)
	require.Greater(t, meta.ToolsChars, 10)
	require.Equal(t, "Explain Go generics", meta.PromptPreview)
}

func TestExtractUsageRequestMetadata_AnthropicMessagesAndFallback(t *testing.T) {
	body := []byte(`{
		"model": "claude-sonnet-4-5",
		"system": [
			{"type": "text", "text": "You are Claude."},
			{"type": "text", "text": "Be concise."}
		],
		"messages": [
			{"role": "assistant", "content": [{"type": "text", "text": "Fallback readable text"}]}
		],
		"tools": [
			{"name": "bash", "description": "run shell"},
			{"name": "edit", "description": "edit file"}
		]
	}`)

	meta := ExtractUsageRequestMetadata(body)
	require.NotNil(t, meta)
	require.Equal(t, 1, meta.MessageCount)
	require.Equal(t, utf8.RuneCountInString("You are Claude.")+utf8.RuneCountInString("Be concise."), meta.SystemChars)
	require.Equal(t, 2, meta.ToolsCount)
	require.Equal(t, "Fallback readable text", meta.PromptPreview)
}

func TestExtractUsageRequestMetadata_Gemini(t *testing.T) {
	body := []byte(`{
		"systemInstruction": {
			"parts": [{"text": "Act as a SQL reviewer."}]
		},
		"contents": [
			{"role": "user", "parts": [{"text": "First turn"}]},
			{"role": "model", "parts": [{"text": "Model reply"}]},
			{"role": "user", "parts": [{"text": "Review this index"}]}
		],
		"tools": [
			{"functionDeclarations": [{"name": "fn1"}, {"name": "fn2"}]},
			{"googleSearch": {}}
		]
	}`)

	meta := ExtractUsageRequestMetadata(body)
	require.NotNil(t, meta)
	require.Equal(t, 3, meta.MessageCount)
	require.Equal(t, utf8.RuneCountInString("Act as a SQL reviewer."), meta.SystemChars)
	require.Equal(t, 3, meta.ToolsCount)
	require.Greater(t, meta.ToolsChars, 20)
	require.Equal(t, "Review this index", meta.PromptPreview)
}

func TestExtractUsageRequestMetadata_MalformedAndOversizedBodiesSafe(t *testing.T) {
	empty := ExtractUsageRequestMetadata(nil)
	require.NotNil(t, empty)
	require.Equal(t, 0, empty.RequestBodyBytes)
	require.Equal(t, "", empty.PromptPreview)

	invalid := ExtractUsageRequestMetadata([]byte("not-json-at-all{{{"))
	require.NotNil(t, invalid)
	require.Equal(t, len("not-json-at-all{{{"), invalid.RequestBodyBytes)
	require.Equal(t, 0, invalid.MessageCount)
	require.Equal(t, "", invalid.PromptPreview)

	oversized := make([]byte, usageRequestMetadataMaxParseBytes+10)
	oversized[0] = '{'
	oversized[len(oversized)-1] = '}'
	got := ExtractUsageRequestMetadata(oversized)
	require.NotNil(t, got)
	require.Equal(t, len(oversized), got.RequestBodyBytes)
	require.Equal(t, 0, got.MessageCount)
}

func TestExtractUsageRequestMetadata_ObjectSystemFieldsDoNotRecurse(t *testing.T) {
	payloads := []string{
		`{"system": {}}`,
		`{"instructions": {}}`,
		`{"systemInstruction": {"role": "user"}}`,
		`{"system_instruction": {}}`,
		`{"system": {"nested": {"a": 1}}, "instructions": {"foo": "bar"}, "systemInstruction": {"parts": []}}`,
	}
	for _, raw := range payloads {
		meta := ExtractUsageRequestMetadata([]byte(raw))
		require.NotNil(t, meta)
		require.Equal(t, len(raw), meta.RequestBodyBytes)
		require.Equal(t, 0, meta.SystemChars)
	}
}

func TestTruncatePromptPreview_UTF8AndWhitespace(t *testing.T) {
	raw := "  你好，世界！\n\t  🚀  " + strings.Repeat("测", 600)
	got := TruncatePromptPreview(raw, UsageRequestMetadataPromptPreviewMaxRunes)
	require.True(t, utf8.ValidString(got))
	require.Equal(t, UsageRequestMetadataPromptPreviewMaxRunes, utf8.RuneCountInString(got))
	require.True(t, strings.HasPrefix(got, "你好，世界！ 🚀 测"))
	require.NotContains(t, got, "\n")
	require.NotContains(t, got, "\t")
}

func TestResolveCompactSessionKey(t *testing.T) {
	require.Equal(t, "explicit-sess", ResolveCompactSessionKey("  explicit-sess  ", "cache-key-1"))
	require.Equal(t, "cache-key-1", ResolveCompactSessionKey("   ", " cache-key-1 "))
	require.Equal(t, "", ResolveCompactSessionKey("", ""))

	longA := strings.Repeat("a", 200) + "-1"
	longB := strings.Repeat("a", 200) + "-2"
	keyA := ResolveCompactSessionKey("", longA)
	keyB := ResolveCompactSessionKey("", longB)
	require.LessOrEqual(t, utf8.RuneCountInString(keyA), usageRequestMetadataMaxCompactSessionKeyLen)
	require.LessOrEqual(t, utf8.RuneCountInString(keyB), usageRequestMetadataMaxCompactSessionKeyLen)
	require.NotEqual(t, keyA, keyB)
}
