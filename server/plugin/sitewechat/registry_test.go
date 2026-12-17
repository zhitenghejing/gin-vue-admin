package sitewechat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/time/rate"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testRegistry(t *testing.T) (Registry, string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	reg := Registry{DB: db}
	require.NoError(t, db.AutoMigrate(&sitecontrol.Person{}, &model.SysUser{}))
	require.NoError(t, reg.Migrate())
	person := sitecontrol.Person{ID: uuid.NewString(), Name: "张三", Kind: sitecontrol.Employee,
		Issuer: "https://sso.example/realms/pilot", Subject: "keycloak-subject", Active: true}
	require.NoError(t, db.Create(&person).Error)
	return reg, person.ID
}

func TestLocalMiniLoginAlongsideSSO(t *testing.T) {
	registry, _ := testRegistry(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.DefaultCost)
	require.NoError(t, err)
	user := model.SysUser{UUID: uuid.New(), Username: "local-test", Password: string(hash), Enable: 1}
	require.NoError(t, registry.DB.Create(&user).Error)
	require.NoError(t, registry.DB.Create(&model.SysUser{UUID: uuid.New(), Username: "admin", Password: string(hash), Enable: 1}).Error)
	cfg := configuration{Origin: "https://control.example", Issuer: "https://sso.example/realms/pilot", MiniAppID: "wxLocal",
		MiniSecret: "test-secret", EnableSSO: true, LocalUserID: user.UUID}
	e := endpoint{registry: registry, config: cfg, localAttempts: rate.NewLimiter(rate.Every(time.Hour), 10),
		identity: func(context.Context, string, string) (string, error) {
			t.Fatal("local account should not require Keycloak")
			return "", system.ErrIdentityDenied
		},
		http: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			require.Equal(t, "api.weixin.qq.com", r.URL.Host)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"openid":"test-openid"}`))}, nil
		})}}
	router := gin.New()
	router.GET("/options", e.miniAuthOptions)
	router.POST("/password", e.miniPasswordLogin)
	router.POST("/wechat", e.miniLogin)
	router.POST("/link", e.miniLink)
	router.POST("/logout", e.miniLogout)
	router.GET("/sites", e.miniSites)
	call := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	options := call("GET", "/options", "", "")
	require.Equal(t, 200, options.Code)
	require.JSONEq(t, `{"code":0,"data":{"localPassword":true,"sso":true},"msg":"成功"}`, options.Body.String())
	require.Equal(t, 401, call("POST", "/password", "", `{"username":"admin","password":"test-password"}`).Code)
	require.Equal(t, 401, call("POST", "/password", "", `{"username":"local-test","password":"invalid"}`).Code)
	res := call("POST", "/password", "", `{"username":"local-test","password":"test-password"}`)
	require.Equal(t, 200, res.Code)
	var response struct{ Data miniLoginResult }
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &response))
	require.Equal(t, "local", response.Data.Method)
	require.True(t, response.Data.Authenticated)
	require.False(t, response.Data.WechatBound)
	token := response.Data.Token
	require.JSONEq(t, `{"code":0,"data":[],"msg":"成功"}`, call("GET", "/sites", token, "").Body.String())
	require.Equal(t, 200, call("POST", "/link", token, `{"code":"native-wechat-code"}`).Code)
	require.Equal(t, 200, call("POST", "/logout", token, "").Code)
	require.Equal(t, 401, call("GET", "/sites", token, "").Code)
	res = call("POST", "/wechat", "", `{"code":"other-native-wechat-code"}`)
	require.Equal(t, 200, res.Code)
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &response))
	require.Equal(t, "wechat", response.Data.Method)
	require.True(t, response.Data.WechatBound)
	require.Equal(t, 200, call("GET", "/sites", response.Data.Token, "").Code)

	newHash, err := bcrypt.GenerateFromPassword([]byte("new-test-password"), bcrypt.DefaultCost)
	require.NoError(t, err)
	require.NoError(t, registry.DB.Model(&user).Update("password", string(newHash)).Error)
	require.Equal(t, 401, call("GET", "/sites", response.Data.Token, "").Code)
	require.Equal(t, 401, call("POST", "/password", "", `{"username":"local-test","password":"test-password"}`).Code)
	res = call("POST", "/password", "", `{"username":"local-test","password":"new-test-password"}`)
	require.Equal(t, 200, res.Code)
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &response))
	require.True(t, response.Data.WechatBound)
	require.NoError(t, registry.DB.Model(&user).Update("enable", 2).Error)
	require.Equal(t, 401, call("GET", "/sites", response.Data.Token, "").Code)
	require.Equal(t, 401, call("POST", "/password", "", `{"username":"local-test","password":"new-test-password"}`).Code)
	require.Equal(t, 403, call("POST", "/wechat", "", `{"code":"blocked-wechat-code"}`).Code)
}

func TestRegisterLocalMiniAccountDoesNotGrantSiteAccess(t *testing.T) {
	registry, _ := testRegistry(t)
	control := sitecontrol.Service{DB: registry.DB}
	require.NoError(t, control.Migrate())
	ctx := context.Background()
	tenant, err := control.SaveTenant(ctx, 1, sitecontrol.Tenant{Name: "客户甲"})
	require.NoError(t, err)
	user := model.SysUser{UUID: uuid.New(), Username: "gvalocal", Enable: 1}
	require.NoError(t, registry.DB.Create(&user).Error)
	e := endpoint{control: control, config: configuration{Origin: "https://control.example", LocalUserID: user.UUID}}
	input := localAccountInput{TenantID: tenant.ID, LocalUsername: "read-only-user", Active: true}
	require.NoError(t, e.registerLocalPerson(ctx, 1, input))
	person, err := e.localAccountPerson(ctx)
	require.NoError(t, err)
	require.Equal(t, tenant.ID, person.TenantID)
	require.Equal(t, "gvalocal", person.Name)
	require.Equal(t, "read-only-user", person.LocalUsername)
	require.Equal(t, e.localIssuer(), person.Issuer)
	require.Equal(t, user.UUID.String(), person.Subject)
	require.ErrorIs(t, e.registerLocalPerson(ctx, 1, input), sitecontrol.ErrConflict)

	sites, err := control.ChannelSites(ctx, person.ID, sitecontrol.Mobile)
	require.NoError(t, err)
	require.Empty(t, sites)

	input.PersonID = person.ID
	input.Active = false
	require.ErrorIs(t, e.registerLocalPerson(ctx, 1, input), sitecontrol.ErrConflict)
	input.ConfirmDeactivation = true
	require.NoError(t, e.registerLocalPerson(ctx, 1, input))
	inactive, err := e.localAccountPerson(ctx)
	require.NoError(t, err)
	require.Equal(t, person.ID, inactive.ID)
	require.False(t, inactive.Active)
}

func TestCodeCanOnlyBindItsAppAndChannelOnce(t *testing.T) {
	registry, person := testRegistry(t)
	ctx := context.Background()
	code, err := registry.CreateCode(ctx, person, sitecontrol.Mobile, "wxMini")
	require.NoError(t, err)
	_, err = registry.Redeem(ctx, code, sitecontrol.Notify, "wxMini", "openid-a")
	require.ErrorIs(t, err, ErrBinding)
	_, err = registry.Redeem(ctx, code, sitecontrol.Mobile, "wxWrong", "openid-a")
	require.ErrorIs(t, err, ErrBinding)
	linked, err := registry.Redeem(ctx, code, sitecontrol.Mobile, "wxMini", "openid-a")
	require.NoError(t, err)
	require.Equal(t, person, linked)
	_, err = registry.Redeem(ctx, code, sitecontrol.Mobile, "wxMini", "openid-a")
	require.ErrorIs(t, err, ErrBinding)
	code, err = registry.CreateCode(ctx, person, sitecontrol.Notify, "wxOfficial")
	require.NoError(t, err)
	_, err = registry.Redeem(ctx, code, sitecontrol.Notify, "wxOfficial", "openid-b")
	require.NoError(t, err)
	require.NoError(t, registry.Revoke(ctx, sitecontrol.Mobile, "wxMini", "openid-a"))
	_, err = registry.LookupPerson(ctx, sitecontrol.Mobile, "wxMini", person)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	official, err := registry.LookupPerson(ctx, sitecontrol.Notify, "wxOfficial", person)
	require.NoError(t, err)
	require.Equal(t, "openid-b", official)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMiniAccountLoginBindAndWeChatSignIn(t *testing.T) {
	registry, person := testRegistry(t)
	ctx := context.Background()
	const issuer = "https://sso.example/realms/pilot"
	const subject = "keycloak-subject"
	const appID = "wxMini"
	boundAccountEnabled := true
	e := endpoint{registry: registry, config: configuration{Issuer: issuer, MiniAppID: appID, MiniSecret: "test-secret", EnableSSO: true},
		bindingURL: "https://control.example/api/site-wechat/bind",
		identity: func(_ context.Context, actualIssuer, actualSubject string) (string, error) {
			require.Equal(t, issuer, actualIssuer)
			switch actualSubject {
			case subject:
				if boundAccountEnabled {
					return "alice", nil
				}
			case "staff-without-site":
				return "bob", nil
			}
			return "", system.ErrIdentityDenied
		},
		http: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			require.Equal(t, "api.weixin.qq.com", r.URL.Host)
			require.Equal(t, appID, r.URL.Query().Get("appid"))
			openID := "openid-" + r.URL.Query().Get("js_code")
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"openid":%q,"session_key":"not-for-the-client"}`, openID)))}, nil
		})}}
	router := gin.New()
	router.POST("/login", e.miniLogin)
	router.POST("/link", e.miniLink)
	router.POST("/unlink", e.miniUnlink)
	router.POST("/logout", e.miniLogout)
	router.POST("/start", e.miniSSOStart)
	router.POST("/resume", e.miniSSOResume)
	router.POST("/bind/resume", e.confirmMiniResume)
	router.POST("/exchange", e.miniSSOExchange)
	router.GET("/sites", e.miniSites)
	router.GET("/sites/:site/:resource", e.miniList)
	router.GET("/session-person", func(c *gin.Context) {
		_, user, ok := e.readMini(c)
		if ok {
			miniOK(c, user.ID)
		}
	})
	call := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	start := func() miniSSOStartResult {
		res := call("POST", "/start", "", "")
		require.Equal(t, 200, res.Code)
		var result struct{ Data miniSSOStartResult }
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
		require.NotEmpty(t, result.Data.Ticket)
		require.NotContains(t, result.Data.LoginURL, result.Data.Ticket)
		require.Contains(t, result.Data.LoginURL, result.Data.Challenge)
		return result.Data
	}
	readSession := func(res *httptest.ResponseRecorder, authenticated, linked bool) miniLoginResult {
		var result struct{ Data miniLoginResult }
		require.Equal(t, 200, res.Code, res.Body.String())
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
		require.NotContains(t, res.Body.String(), "not-for-the-client")
		require.Equal(t, authenticated, result.Data.Authenticated)
		require.Equal(t, linked, result.Data.WechatBound)
		return result.Data
	}
	prove := func(request miniSSOStartResult, subjectID string) string {
		flow := browserFlow{LoginChallenge: digest(request.Challenge), Channel: sitecontrol.Mobile, AppID: appID}
		code, err := registry.completeMiniLogin(ctx, flow, issuer, subjectID)
		require.NoError(t, err)
		_, err = registry.completeMiniLogin(ctx, flow, issuer, subjectID)
		require.ErrorIs(t, err, ErrBinding)
		return code
	}
	exchange := func(ticket, receipt string) *httptest.ResponseRecorder {
		return call("POST", "/exchange", "", fmt.Sprintf(`{"ticket":%q,"code":%q}`, ticket, receipt))
	}
	wxCode := `{"code":"a"}`
	anon := readSession(call("POST", "/login", "", wxCode), false, false)
	require.Empty(t, anon.Token)
	recovery := start()
	resume := func(proof string) *httptest.ResponseRecorder {
		return call("POST", "/resume", "", fmt.Sprintf(`{"ticket":%q,"proof":%q}`, recovery.Ticket, proof))
	}
	require.NotContains(t, resume("").Body.String(), "proof")
	browserCode := prove(recovery, subject)
	var status struct {
		Data struct {
			Proof string
		}
	}
	require.NoError(t, json.Unmarshal(resume("").Body.Bytes(), &status))
	proof := status.Data.Proof
	require.Len(t, proof, 43)
	require.NotEqual(t, browserCode, proof)
	require.Equal(t, 403, exchange(recovery.Ticket, proof).Code)
	confirm := func(cookie, origin string) int {
		req := httptest.NewRequest("POST", "/bind/resume", strings.NewReader(fmt.Sprintf(`{"proof":%q}`, proof)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		req.AddCookie(&http.Cookie{Name: resumeCookie, Value: cookie})
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res.Code
	}
	require.Equal(t, 403, confirm(browserCode, "https://other.example"))
	require.Equal(t, 403, confirm(strings.Repeat("x", 43), "https://control.example"))
	require.Contains(t, resume(proof).Body.String(), `"confirmed":false`)
	require.Equal(t, 204, confirm(browserCode, "https://control.example"))
	require.Contains(t, resume(proof).Body.String(), `"confirmed":true`)
	require.Equal(t, 403, exchange(start().Ticket, proof).Code)
	recovered := readSession(exchange(recovery.Ticket, proof), true, false)
	require.Equal(t, 403, exchange(recovery.Ticket, browserCode).Code)
	require.Equal(t, 403, resume(proof).Code)
	require.Equal(t, 200, call("POST", "/logout", recovered.Token, "").Code)
	require.Equal(t, 401, call("POST", "/link", "", wxCode).Code)
	first, second := start(), start()
	receipt := prove(first, subject)
	require.Equal(t, 403, exchange(second.Ticket, receipt).Code)
	alice := readSession(exchange(first.Ticket, receipt), true, false)
	require.Equal(t, "alice", alice.Username)
	require.Equal(t, 403, exchange(first.Ticket, receipt).Code)
	require.Contains(t, call("GET", "/session-person", alice.Token, "").Body.String(), person)
	require.Equal(t, 200, call("POST", "/link", alice.Token, wxCode).Code)
	require.Equal(t, 200, call("POST", "/link", alice.Token, wxCode).Code)
	require.Equal(t, 409, call("POST", "/link", alice.Token, `{"code":"different-wechat"}`).Code)
	bob := readSession(exchange(second.Ticket, prove(second, "staff-without-site")), true, false)
	noSites := call("GET", "/sites", bob.Token, "")
	require.Equal(t, 200, noSites.Code)
	require.JSONEq(t, `{"code":0,"data":[],"msg":"成功"}`, noSites.Body.String())
	require.Equal(t, 403, call("GET", "/sites/example/alerts", bob.Token, "").Code)
	require.Equal(t, 409, call("POST", "/link", bob.Token, wxCode).Code)
	wechat := readSession(call("POST", "/login", "", wxCode), true, true)
	require.Equal(t, "alice", wechat.Username)
	require.Equal(t, 403, call("POST", "/unlink", wechat.Token, "").Code)
	boundAccountEnabled = false
	require.Equal(t, 401, call("GET", "/session-person", wechat.Token, "").Code)
	require.Equal(t, 403, call("POST", "/login", "", wxCode).Code)
	boundAccountEnabled = true
	require.Equal(t, 200, call("POST", "/unlink", alice.Token, "").Code)
	require.Equal(t, 401, call("GET", "/session-person", wechat.Token, "").Code)
	require.Empty(t, readSession(call("POST", "/login", "", wxCode), false, false).Token)
	require.Equal(t, 200, call("POST", "/logout", bob.Token, "").Code)
	require.Equal(t, 401, call("GET", "/sites", bob.Token, "").Code)
	require.NoError(t, registry.DB.Model(&sitecontrol.Person{}).Where("id = ?", person).Update("session_version", 1).Error)
	require.Equal(t, 401, call("GET", "/session-person", alice.Token, "").Code)
}

func TestMiniBindingMigrationDoesNotRestoreAnUnlinkedAccount(t *testing.T) {
	registry, personID := testRegistry(t)
	ctx := context.Background()
	const appID = "wxMini"
	const issuer = "https://sso.example/realms/pilot"
	code, err := registry.CreateCode(ctx, personID, sitecontrol.Mobile, appID)
	require.NoError(t, err)
	_, err = registry.Redeem(ctx, code, sitecontrol.Mobile, appID, "openid-a")
	require.NoError(t, err)
	require.NoError(t, registry.migrateMiniBindings(issuer, appID))
	var row miniIdentityBinding
	require.NoError(t, registry.DB.First(&row, "app_id = ? AND open_id = ?", appID, "openid-a").Error)
	require.Equal(t, "keycloak-subject", row.Subject)
	require.NoError(t, registry.DB.Delete(&row).Error)
	require.NoError(t, registry.migrateMiniBindings(issuer, appID))
	require.ErrorIs(t, registry.DB.First(&row, "app_id = ? AND open_id = ?", appID, "openid-a").Error, gorm.ErrRecordNotFound)
}
