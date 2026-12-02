package sitewechat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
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
	require.NoError(t, db.AutoMigrate(&sitecontrol.Person{}))
	require.NoError(t, reg.Migrate())
	person := sitecontrol.Person{ID: uuid.NewString(), Name: "张三", Kind: sitecontrol.Employee,
		Issuer: "https://sso.example/realms/pilot", Subject: "keycloak-subject", Active: true}
	require.NoError(t, db.Create(&person).Error)
	return reg, person.ID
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

func TestMiniLoginExchangesCodeAndUnlinkRevokesSession(t *testing.T) {
	registry, person := testRegistry(t)
	gin.SetMode(gin.TestMode)
	reqs := 0
	e := endpoint{registry: registry, config: configuration{Origin: "https://control.example", MiniAppID: "wxMini", MiniSecret: "test-secret"},
		http: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			reqs++
			require.Equal(t, "api.weixin.qq.com", r.URL.Host)
			require.Equal(t, "wxMini", r.URL.Query().Get("appid"))
			require.Equal(t, "valid-test-code", r.URL.Query().Get("js_code"))
			res := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"openid":"openid-a","session_key":"not-for-the-client"}`))}
			return res, nil
		})}}
	router := gin.New()
	router.POST("/login", e.miniLogin)
	router.POST("/link", e.miniLink)
	router.POST("/unlink", e.miniUnlink)
	router.GET("/detail/:reference", e.miniAlertReference)
	call := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	readSession := func(res *httptest.ResponseRecorder, bound bool) string {
		var result struct {
			Data struct {
				Token string
				Bound bool
			}
		}
		require.Equal(t, 200, res.Code, res.Body.String())
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &result))
		require.NotContains(t, res.Body.String(), "not-for-the-client")
		require.Equal(t, bound, result.Data.Bound)
		return result.Data.Token
	}
	anon := readSession(call("POST", "/login", "", `{"code":"valid-test-code"}`), false)
	require.Equal(t, 1, reqs)
	require.Equal(t, 403, call("GET", "/detail/no-access", anon, "").Code)
	code, err := registry.CreateCode(context.Background(), person, sitecontrol.Mobile, "wxMini")
	require.NoError(t, err)
	active := readSession(call("POST", "/link", anon, `{"code":"`+code+`"}`), true)
	require.Equal(t, 401, call("GET", "/detail/revoked", anon, "").Code)
	ref, err := registry.CreateAlertReference(context.Background(), "site-a", "different-person", 1, time.Now().Add(time.Minute))
	require.NoError(t, err)
	require.Equal(t, 404, call("GET", "/detail/"+ref, active, "").Code)
	require.Equal(t, 200, call(http.MethodPost, "/unlink", active, "{}").Code)
	require.Equal(t, 401, call("GET", "/detail/"+ref, active, "").Code)
}
