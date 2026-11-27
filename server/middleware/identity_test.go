package middleware

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestIdentitySecretsNotRecorded(t *testing.T) {
	var value any
	require.NoError(t, json.Unmarshal([]byte(`{"userName":"operator","password":"private","nested":{"refreshToken":"private","clientSecret":"private"},"items":[{"newPassword":"private"}]}`), &value))
	redactIdentitySecrets(value)
	data, err := json.Marshal(value)
	require.NoError(t, err)
	require.NotContains(t, string(data), "private")
	require.Contains(t, string(data), "operator")
}
