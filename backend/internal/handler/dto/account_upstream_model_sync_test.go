package dto

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// supports_upstream_model_sync 恒输出，且与 service.SupportsUpstreamModelSync 一致。
func TestAccountFromServiceShallow_SupportsUpstreamModelSync(t *testing.T) {
	accounts := []*service.Account{
		{ID: 1, Platform: service.PlatformGemini, Type: service.AccountTypeServiceAccount},
		{ID: 2, Platform: service.PlatformAnthropic, Type: service.AccountTypeBedrock},
	}
	for _, account := range accounts {
		out := AccountFromServiceShallow(account)
		require.Equal(t, service.SupportsUpstreamModelSync(account), out.SupportsUpstreamModelSync)

		payload, err := json.Marshal(out)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(payload, &decoded))
		require.Contains(t, decoded, "supports_upstream_model_sync")
	}
	require.True(t, AccountFromServiceShallow(accounts[0]).SupportsUpstreamModelSync)
	require.False(t, AccountFromServiceShallow(accounts[1]).SupportsUpstreamModelSync)
}
