package sitecontrol

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestWechatAdministrationWithoutFiles(t *testing.T) {
	t.Setenv("GVA_SITE_WECHAT_CONFIG", "")
	t.Setenv("GVA_SITE_OFFICIAL_CONFIG", "")
	prior := global.GVA_DB
	t.Cleanup(func() { global.GVA_DB = prior })
	s := openService(t)
	global.GVA_DB = s.DB
	require.NoError(t, s.DB.AutoMigrate(&identity.SysBaseMenu{}, &identity.SysAuthorityMenu{}, &identity.SysApi{}))
	_, err := registerAccess(s.DB, operatorPolicy{byRole: true}, map[uint]bool{9528: true})
	require.NoError(t, err)
	var menu identity.SysBaseMenu
	require.NoError(t, s.DB.First(&menu, "name = ?", "site-control-wechat").Error)
	require.Equal(t, "plugin/site-control/view/wechat.vue", menu.Component)
	for _, path := range []string{"/site-control/wechat/settings", "/site-control/official/settings"} {
		for _, method := range []string{"GET", "POST"} {
			for role, want := range map[string]bool{"888": true, "9528": false} {
				ok, err := utils.GetCasbin().Enforce(role, path, method)
				require.NoError(t, err)
				require.Equal(t, want, ok)
			}
		}
	}
}

func TestChannelSettingsArePrivateAndVersioned(t *testing.T) {
	f := automaticAPI(t)
	t.Setenv("GVA_SITE_CONTROL_ENABLED", "true")
	t.Setenv("GVA_SITE_CONTROL_ADMIN_USER_IDS", strconv.Itoa(int(f.op.ID)))
	const secret = "1234567890abcdef1234567890abcdef"
	settings := ChannelSettings{Service: f.api.service, Channel: Mobile}
	call := func(role uint, body string) string {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(method, "/site-control/wechat/settings", strings.NewReader(body))
		c.Set("claims", &request.CustomClaims{BaseClaims: request.BaseClaims{ID: f.op.ID, AuthorityId: role}, SessionID: f.op.SessionID})
		settings.Handle(c)
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		res := rec.Body.String()
		require.NotContains(t, res, secret)
		require.NotContains(t, res, `"secret":`)
		var parsed struct{ Code int }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &parsed))
		return res
	}
	require.Contains(t, call(888, ""), `"version":0`)
	first := `{"version":0,"enabled":true,"appId":"wx0123456789abcdef","secret":"` + secret + `"}`
	require.Contains(t, call(9528, first), `"code":7`)
	require.Contains(t, call(888, first), `"code":0`)
	require.Contains(t, call(888, ""), `"hasSecret":true`)
	require.Contains(t, call(888, first), `"code":7`)
	require.Contains(t, call(888, `{"version":1,"originalAppId":"wx0123456789abcdef","appId":"wx1111111111111111","enabled":true}`), `"code":7`)
	require.Contains(t, call(888, `{"version":1,"originalAppId":"wx0123456789abcdef","appId":"wx0123456789abcdef","enabled":false}`), `"code":0`)
	require.Contains(t, call(888, ""), `"enabled":false`)
	require.Contains(t, call(888, ""), `"hasSecret":true`)
	var stored wechatSetting
	require.NoError(t, f.api.service.DB.First(&stored, "channel = ?", Mobile).Error)
	require.NotContains(t, stored.Sealed, secret)
	require.False(t, channelEnabled(f.api.service.DB, Mobile))
	settings.Channel = Notify
	settings.Origin = "https://console.test:2443"
	official := `{"version":0,"enabled":true,"label":"告警","miniAppId":"wx0123456789abcdef","appId":"wx2222222222222222","secret":"` + secret + `","templates":[{"id":"t1","summaryField":"thing1"}]}`
	require.Contains(t, call(9528, official), `"code":7`)
	require.Contains(t, call(888, official), `"code":0`)
	require.Contains(t, call(888, ""), `"hasSecret":true`)
	apps, err := settings.Active(f.api.service.DB)
	require.NoError(t, err)
	require.Len(t, apps, 1)
	require.Equal(t, settings.Origin, apps[0].Origin)
	require.Equal(t, secret, apps[0].Secret)
	require.Equal(t, "t1", apps[0].Templates[0].ID)
	require.True(t, channelEnabled(f.api.service.DB, Notify))

}

func TestWechatClientHasItsOwnCallbackAndSurvivesReload(t *testing.T) {
	f := automaticAPI(t)
	t.Setenv("GVA_SITE_CUSTOMER_OIDC_CONFIG", "")
	global.GVA_CONFIG.Identity.RedirectURL = "https://console.test:2443/api/admin/auth/callback"
	global.GVA_CONFIG.Identity.FrontendURL = "https://console.test:2443/"
	global.GVA_CONFIG.Identity.LogoutRedirectURL = "https://console.test:2443/"
	global.GVA_CONFIG.Identity.ConsoleMFAACR = "mfa"
	for i := 0; i < 2; i++ {
		login, err := f.api.service.WechatLogin(t.Context(), i == 0)
		require.NoError(t, err)
		require.NotEmpty(t, login.ClientSecret)
		require.NotEqual(t, global.GVA_CONFIG.Identity.ClientID, login.ClientID)
		created, ok := f.clients.Load(login.ClientID)
		require.True(t, ok)
		require.Equal(t, []string{"https://console.test:2443/api/site-wechat/bind/callback"}, created.(testRegistration).RedirectURIs)
		require.Equal(t, created.(testRegistration).Secret, login.ClientSecret)
	}
}

func TestConsolePasswordForPortalAndWechat(t *testing.T) {
	f := automaticAPI(t)
	cfg := &global.GVA_CONFIG.Identity
	cfg.RedirectURL = "https://console.test:2443/api/admin/auth/callback"
	cfg.FrontendURL = "https://console.test:2443/"
	cfg.LogoutRedirectURL = "https://console.test:2443/"
	cfg.ConsoleMFAACR = "company-password"
	file := filepath.Join(t.TempDir(), "portal.json")
	t.Setenv("GVA_SITE_CUSTOMER_OIDC_CONFIG", file)
	const gateway = `{"clientId":"portal","clientSecret":"test","requiredACR":"mfa","browserFlowId":"gateway-flow"`
	write := func(extra string) *customerPortal {
		require.NoError(t, os.WriteFile(file, []byte(gateway+extra+"}"), 0600))
		p, err := loadCustomerPortal(file, "/site-control/customer")
		require.NoError(t, err)
		return p
	}
	loginACR := func(p *customerPortal) string {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("GET", "https://console.test:2443/api/site-control/customer/login", nil)
		f.api.beginCustomerLogin(c, p)
		require.Equal(t, 303, rec.Code)
		address, err := url.Parse(rec.Header().Get("Location"))
		require.NoError(t, err)
		acr := address.Query().Get("acr_values")
		require.Contains(t, address.Query().Get("claims"), `"values":["`+acr+`"]`)
		return acr
	}
	require.Equal(t, "mfa", loginACR(write("")))
	portal := write(`,"consolePasswordFlowId":"console-flow"`)
	f.api.portal = portal
	require.Equal(t, "company-password", loginACR(portal))
	require.Equal(t, "mfa", f.api.siteACR())
	login, err := f.api.service.WechatLogin(t.Context(), true)
	require.NoError(t, err)
	require.Equal(t, "company-password", login.RequiredACR)
	// Migrating the login policy must reuse the sealed credential and the registered callback.
	id := "gva-wechat-" + credentialDigest("https://console.test:2443/api/site-wechat/bind/callback|mfa|gateway-flow")[:24]
	require.Equal(t, id, login.ClientID)
	registered, ok := f.clients.Load(id)
	require.True(t, ok)
	client := registered.(testRegistration)
	require.Equal(t, "console-flow", client.FlowOverrides["browser"])
	require.Equal(t, "gva-console", client.Attributes["login_theme"])
	require.JSONEq(t, `{"company-password":1}`, client.Attributes["acr.loa.map"])
	require.Equal(t, "company-password", client.Attributes["minimum.acr.value"])
	require.Equal(t, "company-password", client.Attributes["default.acr.values"])
	t.Setenv("GVA_SITE_WECHAT_ORIGIN", "https://wx.example")
	separate, err := f.api.service.WechatLogin(t.Context(), true)
	require.NoError(t, err)
	require.NotEqual(t, id, separate.ClientID)
	registered, ok = f.clients.Load(separate.ClientID)
	require.True(t, ok)
	require.Equal(t, []string{"https://wx.example/api/site-wechat/bind/callback"}, registered.(testRegistration).RedirectURIs)
	cfg.ConsoleMFAACR = "mfa"
	_, err = loadCustomerPortal(file, "/site-control/customer")
	require.ErrorIs(t, err, ErrInvalid)
}
