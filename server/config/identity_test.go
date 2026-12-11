package config

import (
	"encoding/base64"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func validIdentityConfig() Identity {
	return Identity{Enabled: true, Issuer: "https://id.example/realms/test", ClientID: "admin", ClientSecret: "private-client-secret", ServiceClientID: "directory", ServiceClientSecret: "private-directory-secret", RedirectURL: "https://app.example/api/admin/auth/callback", FrontendURL: "https://app.example/#/auth/callback", LogoutRedirectURL: "https://app.example/#/login", EncryptionKey: base64.StdEncoding.EncodeToString(make([]byte, 32))}
}
func TestIdentityConfig(t *testing.T) {
	c := validIdentityConfig()
	require.NoError(t, c.Validate(strings.Repeat("s", 32)))
	require.Error(t, c.Validate("short"))
	for _, address := range []string{"http://example.com/realms/test", "https://id.example/realms/test?code=x", "https://user:pass@id.example/realms/test", "https://id.example/realms/test#invalid"} {
		bad := c
		bad.Issuer = address
		require.Error(t, bad.Validate(strings.Repeat("s", 32)))
	}
	bad := c
	bad.FrontendURL = "https://another.example/#/auth/callback"
	require.Error(t, bad.Validate(strings.Repeat("s", 32)))
	c.Issuer = "http://127.0.0.1:18080/realms/test"
	require.Error(t, c.Validate(strings.Repeat("s", 32)))
	c.AllowLoopbackHTTP = true
	require.NoError(t, c.Validate(strings.Repeat("s", 32)))
	c.Issuer = "http://192.168.1.2:18080/realms/test"
	require.Error(t, c.Validate(strings.Repeat("s", 32)))
	encoded, err := json.Marshal(c)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "private-client-secret")
	require.NotContains(t, string(encoded), "private-directory-secret")
	require.NotContains(t, string(encoded), c.EncryptionKey)
}
func TestIdentitySecretEnvironment(t *testing.T) {
	c := validIdentityConfig()
	t.Setenv("GVA_IDENTITY_CLIENT_SECRET", "environment-secret")
	require.Equal(t, "environment-secret", c.WithEnvironment().ClientSecret)
}

func TestIdentityDirectoryBaseURLStaysBoundToIssuerRealm(t *testing.T) {
	c := validIdentityConfig()
	t.Setenv("GVA_IDENTITY_DIRECTORY_BASE_URL", "http://keycloak:8080/admin/realms/test")
	c = c.WithEnvironment()
	require.NoError(t, c.Validate(strings.Repeat("s", 32)))
	for _, address := range []string{
		"https://admin.example/admin/realms/another",
		"https://admin.example/admin/realms/test?unexpected=1",
		"https://owner@admin.example/admin/realms/test",
	} {
		c.DirectoryBaseURL = address
		require.Error(t, c.Validate(strings.Repeat("s", 32)))
	}
}

func TestIdentityLANHTTPRequiresExplicitPrivateHost(t *testing.T) {
	c := validIdentityConfig()
	c.Issuer = "http://192.168.0.152:18080/realms/test"
	c.RedirectURL = "http://192.168.0.152:18081/api/admin/auth/callback"
	c.FrontendURL = "http://192.168.0.152:18081/#/auth/callback"
	c.LogoutRedirectURL = "http://192.168.0.152:18081/#/login"
	require.Error(t, c.Validate(strings.Repeat("s", 32)))
	c.DevelopmentHTTPHost = "192.168.0.152"
	require.NoError(t, c.Validate(strings.Repeat("s", 32)))
	for _, host := range []string{"192.168.0.153", "example.com", "8.8.8.8", "127.0.0.1"} {
		require.False(t, c.AllowsHTTPHost(host))
	}
	c.DevelopmentHTTPHost = "8.8.8.8"
	require.Error(t, c.Validate(strings.Repeat("s", 32)))
}

func TestIdentityAutoProvisionRequiresDefaultRole(t *testing.T) {
	c := validIdentityConfig()
	c.AutoProvision = true
	require.Error(t, c.Validate(strings.Repeat("s", 32)))
	c.DefaultAuthorityID = 999001
	require.NoError(t, c.Validate(strings.Repeat("s", 32)))
}
