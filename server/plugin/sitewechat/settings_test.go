package sitewechat

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/config"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestMiniLoginUsesSavedAppAndRotation(t *testing.T) {
	reg, _ := testRegistry(t)
	prior, db := global.GVA_CONFIG, global.GVA_DB
	t.Cleanup(func() { global.GVA_CONFIG, global.GVA_DB = prior, db })
	global.GVA_DB = reg.DB
	t.Setenv("GVA_SITE_CONTROL_ENABLED", "true")
	t.Setenv("GVA_SITE_CONTROL_ADMIN_USER_IDS", "")
	t.Setenv("GVA_IDENTITY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	global.GVA_CONFIG.JWT.SigningKey = strings.Repeat("j", 32)
	global.GVA_CONFIG.Identity = config.Identity{Enabled: true, Issuer: "https://sso.example/realms/test", ClientID: "console", ClientSecret: "secret", ServiceClientID: "directory", ServiceClientSecret: "secret", RedirectURL: "https://test.example/callback", FrontendURL: "https://test.example", LogoutRedirectURL: "https://test.example"}
	svc := sitecontrol.Service{DB: reg.DB}
	require.NoError(t, svc.Migrate())
	require.NoError(t, reg.DB.AutoMigrate(&model.AuthSession{}, &model.IdentityAccount{}, &model.ConsoleAdmission{}))
	user := model.SysUser{Username: "operator", Enable: 1, AuthorityId: 888}
	require.NoError(t, reg.DB.Create(&user).Error)
	require.NoError(t, reg.DB.Create(&model.SysAuthority{AuthorityId: 888, AuthorityName: "admin"}).Error)
	require.NoError(t, reg.DB.Create(&model.SysUserAuthority{SysUserId: user.ID, SysAuthorityAuthorityId: 888}).Error)
	acc := model.IdentityAccount{AdminUserID: user.ID, Subject: "operator", Issuer: global.GVA_CONFIG.Identity.Issuer}
	require.NoError(t, reg.DB.Create(&acc).Error)
	require.NoError(t, reg.DB.Create(&model.ConsoleAdmission{IdentityAccountID: acc.ID, Active: true}).Error)
	session := model.AuthSession{ID: uuid.NewString(), Kind: "admin", IdentityAccountID: acc.ID, UserID: user.ID, AuthorityID: 888, ExpiresAt: time.Now().Add(time.Hour)}
	require.NoError(t, reg.DB.Create(&session).Error)
	settings := sitecontrol.ChannelSettings{Service: svc, Channel: sitecontrol.Mobile}
	app := "wx0123456789abcdef"
	var want string
	hits := 0
	e := endpoint{registry: reg, control: svc, http: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits++
		require.Equal(t, want, r.URL.Query().Get("secret"))
		require.Equal(t, app, r.URL.Query().Get("appid"))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"openid":"test-openid"}`))}, nil
	})}}
	login := e.withMini(settings, endpoint.miniLogin)
	run := func(h gin.HandlerFunc, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(body))
		c.Set("claims", &request.CustomClaims{BaseClaims: request.BaseClaims{ID: user.ID, AuthorityId: 888}, SessionID: session.ID})
		h(c)
		return rec
	}
	require.Equal(t, 503, run(login, `{"code":"one"}`).Code)
	old := ""
	for v, secret := range []string{strings.Repeat("a", 32), strings.Repeat("b", 32), ""} {
		want = secret
		body := fmt.Sprintf(`{"version":%d,"enabled":%t,"originalAppId":"%s","appId":"%s","secret":"%s"}`, v, v < 2, old, app, secret)
		require.Contains(t, run(settings.Handle, body).Body.String(), `"code":0`)
		old = app
		result := run(login, `{"code":"one"}`)
		if v == 2 {
			require.Equal(t, 503, result.Code)
		} else {
			require.Equal(t, 200, result.Code)
		}
	}
	require.Equal(t, 2, hits)
}

func TestRegisterWithoutChannelFile(t *testing.T) {
	reg, _ := testRegistry(t)
	prior, db := global.GVA_CONFIG, global.GVA_DB
	t.Cleanup(func() { global.GVA_CONFIG, global.GVA_DB = prior, db })
	global.GVA_DB = reg.DB
	t.Setenv("GVA_SITE_CONTROL_ENABLED", "true")
	t.Setenv("GVA_SITE_WECHAT_CONFIG", "")
	global.GVA_CONFIG.Identity = config.Identity{Enabled: true, RequireCompanyAdmission: true, Issuer: "https://sso.example/realms/test", RedirectURL: "https://console.example/api/admin/auth/callback"}
	require.NoError(t, (sitecontrol.Service{DB: reg.DB}).Migrate())
	r := gin.New()
	(Plugin{}).Register(r)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", global.GVA_CONFIG.System.RouterPrefix+"/site-wechat/mini/auth-options", nil))
	require.Equal(t, 503, rec.Code)
	for _, path := range []string{"/site-control/wechat/settings", "/site-wechat/bind"} {
		require.True(t, hasRoute(r, global.GVA_CONFIG.System.RouterPrefix+path))
	}
}
func hasRoute(r *gin.Engine, path string) bool {
	for _, info := range r.Routes() {
		if info.Path == path {
			return true
		}
	}
	return false
}
