package dto

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUsageLogFromService_MapsRequestMetadata(t *testing.T) {
	now := time.Date(2026, 12, 3, 2, 40, 0, 0, time.UTC)
	svcLog := &service.UsageLog{
		ID:        99,
		RequestID: "req-99",
		Model:     "gpt-5.4",
		RequestMetadata: &service.UsageRequestMetadata{
			UsageLogID:              99,
			RequestID:               "req-99",
			IsCompact:               true,
			CompactMode:             service.CompactModeBodySignal,
			CompactSessionKey:       "sess-99",
			PreCompactContextBytes:  15000,
			PostCompactContextBytes: 4200,
			MessageCount:            12,
			SystemChars:             320,
			ToolsCount:              4,
			ToolsChars:              1800,
			RequestBodyBytes:        15000,
			PromptPreview:           "compact conversation",
			CreatedAt:               now,
		},
		CreatedAt: now,
	}

	userDTO := UsageLogFromService(svcLog)
	require.NotNil(t, userDTO)
	userEncoded, err := json.Marshal(userDTO)
	require.NoError(t, err)
	require.NotContains(t, string(userEncoded), `"request_metadata"`)

	adminDTO := UsageLogFromServiceAdmin(svcLog)
	require.NotNil(t, adminDTO)
	require.NotNil(t, adminDTO.RequestMetadata)
	require.Equal(t, int64(99), adminDTO.RequestMetadata.UsageLogID)
	require.True(t, adminDTO.RequestMetadata.IsCompact)
	require.Equal(t, service.CompactModeBodySignal, adminDTO.RequestMetadata.CompactMode)
	require.Equal(t, "sess-99", adminDTO.RequestMetadata.CompactSessionKey)
	require.Equal(t, 15000, adminDTO.RequestMetadata.PreCompactContextBytes)
	require.Equal(t, 4200, adminDTO.RequestMetadata.PostCompactContextBytes)
	require.Equal(t, 12, adminDTO.RequestMetadata.MessageCount)
	require.Equal(t, 320, adminDTO.RequestMetadata.SystemChars)
	require.Equal(t, 4, adminDTO.RequestMetadata.ToolsCount)
	require.Equal(t, 1800, adminDTO.RequestMetadata.ToolsChars)
	require.Equal(t, 15000, adminDTO.RequestMetadata.RequestBodyBytes)
	require.Equal(t, "compact conversation", adminDTO.RequestMetadata.PromptPreview)

	encoded, err := json.Marshal(adminDTO)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"request_metadata":{`)
	require.Contains(t, string(encoded), `"is_compact":true`)
}

func TestUsageLogFromService_NilRequestMetadataOmitted(t *testing.T) {
	svcLog := &service.UsageLog{
		ID:        100,
		RequestID: "req-100",
		Model:     "gpt-5.4",
	}

	adminDTO := UsageLogFromServiceAdmin(svcLog)
	require.NotNil(t, adminDTO)
	require.Nil(t, adminDTO.RequestMetadata)

	encoded, err := json.Marshal(adminDTO)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), `"request_metadata"`)
}
