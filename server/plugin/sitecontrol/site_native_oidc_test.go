package sitecontrol

import (
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/require"
)

func TestNativeOIDCExportIsBoundToSavedLANOrigin(t *testing.T) {
	f := automaticAPI(t)
	site := f.add(t)
	const endpoint = "site-control/site/oidc/native"
	input := map[string]string{"siteId": site.ID, "localOrigin": site.LocalOrigin, "redirectURL": "https://wrong.example/callback", "backchannelURL": "http://evil"}
	var first, again nativeOIDCConfig
	f.call(t, endpoint, input, &first)
	var cfg struct {
		Enable, SkipTlsVerify, CoverAttributes                       bool
		RedirectURL, ClientId, ClientSecret, SsoAddr, BackchannelURL string
		DefaultRoles, Scopes                                         []string
		Attributes                                                   struct{ Username, Nickname, Email string }
	}
	require.NoError(t, toml.Unmarshal([]byte(first.TOML), &cfg))
	require.True(t, cfg.Enable)
	require.False(t, cfg.SkipTlsVerify || cfg.CoverAttributes)
	require.Equal(t, site.LocalOrigin+"/callback", cfg.RedirectURL)
	require.Equal(t, testIssuer, cfg.SsoAddr)
	require.Empty(t, cfg.BackchannelURL)
	require.Equal(t, []string{"Guest"}, cfg.DefaultRoles)
	require.Equal(t, []string{"openid", "profile", "email"}, cfg.Scopes)
	require.Equal(t, "sub", cfg.Attributes.Username)
	require.Equal(t, "preferred_username", cfg.Attributes.Nickname)
	require.Equal(t, "email", cfg.Attributes.Email)
	reg, ok := f.clients.Load(cfg.ClientId)
	require.True(t, ok)
	require.Equal(t, []string{cfg.RedirectURL, site.RemoteOrigin + "/site/v17/callback"}, reg.(testRegistration).RedirectURIs)
	require.NotEmpty(t, cfg.ClientSecret)
	require.True(t, reg.(testRegistration).Secret == cfg.ClientSecret)
	existing, ok := f.clients.Load("gva-site-gateway-" + site.ID)
	require.True(t, ok)
	require.False(t, existing.(testRegistration).Secret == cfg.ClientSecret)
	// Even after explicit export, site credentials carry no login configuration.
	_, renewal := f.pair(t, site)
	f.call(t, "site-vpn/renew", renewal, &pairReply{})
	var row nativeOIDCClient
	require.NoError(t, f.api.service.DB.First(&row).Error)
	require.True(t, row.Ready && row.Secret != cfg.ClientSecret)
	f.clients.Delete(cfg.ClientId)
	f.call(t, endpoint, input, &again)
	require.True(t, first == again)
	_, registeredAgain := f.clients.Load(cfg.ClientId)
	require.False(t, registeredAgain)
	f.api.service.automation.settings.OIDCLoopbackByOrigin = map[string]string{site.LocalOrigin: "http://127.0.0.1:18080"}
	f.call(t, endpoint, input, &again)
	require.Contains(t, again.TOML, `BackchannelURL = "http://127.0.0.1:18080"`)
	f.api.service.automation.settings.OIDCLoopbackByOrigin[site.LocalOrigin] = "http://10.0.0.1:80"
	require.NotZero(t, f.call(t, endpoint, input, nil))
	require.NoError(t, f.api.service.DB.Model(&siteInstallation{}).Where("site_id = ?", site.ID).Update("local_origin", "http://192.168.0.31:17000").Error)
	require.NotZero(t, f.call(t, endpoint, input, nil))
	input["localOrigin"] = "http://192.168.0.31:17000"
	f.call(t, endpoint, input, &again)
	require.NotContains(t, again.TOML, cfg.ClientSecret)
	require.Contains(t, again.TOML, `RedirectURL = "http://192.168.0.31:17000/callback"`)
	require.Contains(t, again.TOML, `BackchannelURL = ""`)
	delete(f.api.admins.users, f.op.ID)
	require.NotZero(t, f.call(t, endpoint, input, nil))
}

func TestNativeOIDCLocalOnlyClientUpgradeRequiresExplicitExport(t *testing.T) {
	f := automaticAPI(t)
	site := f.add(t)
	db := f.api.service.DB
	old := nativeOIDCClient{SiteID: site.ID, Origin: site.LocalOrigin, Secret: "previous-local-only", Ready: true}
	require.NoError(t, db.Create(&old).Error)
	_, renewal := f.pair(t, site)
	f.call(t, "site-vpn/renew", renewal, &pairReply{})
	var row nativeOIDCClient
	require.NoError(t, db.First(&row).Error)
	require.Equal(t, old, row)
	var result nativeOIDCConfig
	f.call(t, "site-control/site/oidc/native", map[string]string{"siteId": site.ID, "localOrigin": site.LocalOrigin}, &result)
	require.NoError(t, db.First(&row).Error)
	require.True(t, row.Ready)
	require.Equal(t, site.RemoteOrigin, row.RemoteOrigin)
	reg, ok := f.clients.Load(row.clientID())
	require.True(t, ok)
	require.Equal(t, []string{site.LocalOrigin + "/callback", site.RemoteOrigin + "/site/v17/callback"}, reg.(testRegistration).RedirectURIs)
	require.NotContains(t, result.TOML, old.Secret)
}
