package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/config"
	"github.com/stretchr/testify/require"
)

func companyEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("GVA_PUBLIC_URL", "https://console.example.test")
	t.Setenv("GVA_POSTGRES_PASSWORD", "test-secret-at-least-24-characters")
	t.Setenv("KC_ISSUER", "https://identity.example.test/realms/company")
	t.Setenv("GVA_IDENTITY_CLIENT_ID", "gva-console")
	t.Setenv("GVA_IDENTITY_CLIENT_SECRET", "console-client-secret-for-test")
	t.Setenv("GVA_IDENTITY_SERVICE_CLIENT_ID", "gva-directory")
	t.Setenv("GVA_IDENTITY_SERVICE_CLIENT_SECRET", "directory-client-secret-for-test")
	t.Setenv("GVA_IDENTITY_CONSOLE_MFA_ACR", "company-mfa")
}

func TestRenderCompanyConfigRetainsKeysAndExistingFile(t *testing.T) {
	companyEnvironment(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "private", "config.yaml")
	template := filepath.Join(dir, "default.yaml")
	require.NoError(t, os.WriteFile(template, []byte("jwt:\n  issuer: sample\n  expires-time: 1d\n"), 0o600))

	require.NoError(t, renderCompanyConfig(target, template))
	cfg, err := readConfig(target)
	require.NoError(t, err)
	require.NoError(t, cfg.Identity.Validate(cfg.JWT.SigningKey))
	require.Equal(t, "1d", cfg.JWT.ExpiresTime)
	require.Equal(t, "pgsql", cfg.System.DbType)
	require.Equal(t, "", cfg.System.RouterPrefix)
	require.Equal(t, "https://console.example.test/api/admin/auth/callback", cfg.Identity.RedirectURL)
	require.True(t, cfg.Identity.RequireCompanyAdmission)
	require.False(t, cfg.Identity.AutoProvision)
	require.False(t, cfg.Identity.AllowLoopbackHTTP)
	info, err := os.Stat(target)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	original, err := os.ReadFile(target)
	require.NoError(t, err)

	require.NoError(t, renderCompanyConfig(target, template))
	after, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, original, after)

	t.Setenv("KC_ISSUER", "https://other.example.test/realms/company")
	require.ErrorContains(t, renderCompanyConfig(target, template), "现有致慧配置")
	after, err = os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, original, after)
}

func TestCompanyConfigRequiresHTTPSAndValidPrivateDatabasePassword(t *testing.T) {
	companyEnvironment(t)
	t.Setenv("GVA_PUBLIC_URL", "http://console.example.test")
	_, err := companyRuntimeConfig(config.Server{})
	require.ErrorContains(t, err, "HTTPS")
	t.Setenv("GVA_PUBLIC_URL", "https://console.example.test")
	t.Setenv("GVA_POSTGRES_PASSWORD", "fake-password with whitespace")
	_, err = companyRuntimeConfig(config.Server{})
	require.ErrorContains(t, err, "GVA_POSTGRES_PASSWORD")
}
