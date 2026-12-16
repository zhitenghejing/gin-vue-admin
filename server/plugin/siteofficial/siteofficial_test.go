package siteofficial

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitewechat"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type roundTripper func(*http.Request) (*http.Response, error)

func (t roundTripper) RoundTrip(request *http.Request) (*http.Response, error) { return t(request) }

func jsonResponse(raw string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(raw))}
}

func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	require.NoError(t, db.AutoMigrate(&Setting{}, &Delivery{}, &Consent{}, &BrowserState{}, &BrowserSession{}))
	return db
}

func testApp() App {
	return App{AppID: "wx123456789", Label: "Test service", Origin: "https://official.invalid", MiniAppID: "wx987654321",
		Templates: []Template{{ID: "template", SummaryField: "thing3"}}, secret: "fixture secret"}
}

func TestOAuthRedirectUsesRegisteredAppAndBrowserBoundSingleUseState(t *testing.T) {
	app := testApp()
	calls := 0
	provider := newProvider()
	provider.client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		calls++
		require.Equal(t, "api.weixin.qq.com", r.URL.Host)
		require.Equal(t, "/sns/oauth2/access_token", r.URL.Path)
		require.Equal(t, app.AppID, r.URL.Query().Get("appid"))
		require.Equal(t, "test-code", r.URL.Query().Get("code"))
		return jsonResponse(`{"openid":"provider-owned"}`), nil
	})
	a := api{service{db: openDB(t), apps: map[string]App{app.AppID: app}, provider: provider}}
	router := gin.New()
	router.GET("/api/site-official/start", a.start)
	router.GET("/api/site-official/callback", a.callback)

	start := httptest.NewRecorder()
	router.ServeHTTP(start, httptest.NewRequest("GET", app.Origin+"/api/site-official/start?appId="+app.AppID, nil))
	require.Equal(t, http.StatusFound, start.Code)
	location, err := url.Parse(start.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "open.weixin.qq.com", location.Host)
	require.Equal(t, "snsapi_base", location.Query().Get("scope"))
	require.Equal(t, app.callback(), location.Query().Get("redirect_uri"))
	state := location.Query().Get("state")
	require.NotEmpty(t, state)
	proof := start.Result().Cookies()[0]
	require.True(t, proof.HttpOnly && proof.Secure)
	callbackURL := app.callback() + "?" + url.Values{"state": {state}, "code": {"test-code"}}.Encode()

	missing := httptest.NewRecorder()
	router.ServeHTTP(missing, httptest.NewRequest("GET", callbackURL, nil))
	require.Equal(t, http.StatusForbidden, missing.Code)
	require.Zero(t, calls)

	for i, code := range []int{http.StatusSeeOther, http.StatusForbidden} {
		request := httptest.NewRequest("GET", callbackURL, nil)
		request.AddCookie(proof)
		out := httptest.NewRecorder()
		router.ServeHTTP(out, request)
		require.Equal(t, code, out.Code)
		if i == 0 {
			require.Equal(t, "/api/site-official/binding", out.Header().Get("Location"))
			require.NotContains(t, out.Body.String(), "provider-owned")
		}
	}
	require.Equal(t, 1, calls)
}

func TestDeliveryQueueDeduplicatesAndClosesUnapprovedSites(t *testing.T) {
	db := openDB(t)
	service := service{db: db}
	site := sitecontrol.Site{ID: uuid.NewString(), NotifyEnabled: true}
	require.NoError(t, db.Create(&Setting{SiteID: site.ID, AppID: "wx123456789", TemplateID: "template", Enabled: true}).Error)
	now := time.Now().UTC()
	person := uuid.NewString()
	event := Event{AlertID: 14, RuleID: 3, PersonIDs: []string{person, person}, ExpiresAt: now.Add(time.Hour)}
	require.NoError(t, service.enqueue(context.Background(), site, event, now))
	require.NoError(t, service.enqueue(context.Background(), site, event, now))
	var rows []Delivery
	require.NoError(t, db.Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, person, rows[0].PersonID)
	require.Equal(t, "pending", rows[0].Status)

	site.NotifyEnabled = false
	event.RuleID = 4
	require.ErrorIs(t, service.enqueue(context.Background(), site, event, now), sitecontrol.ErrDenied)
}

func TestQueuedDeliveryRechecksBindingConsentAndFollowingOnRetry(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	control := sitecontrol.Service{DB: db}
	registry := sitewechat.Registry{DB: db}
	require.NoError(t, control.Migrate())
	require.NoError(t, registry.Migrate())
	now := time.Now().UTC()
	app := testApp()
	tenant, err := control.SaveTenant(ctx, 100, sitecontrol.Tenant{Name: "Customer"})
	require.NoError(t, err)
	site, err := control.SaveSite(ctx, 100, sitecontrol.SiteInput{TenantID: tenant.ID, Name: "Site", NotifyEnabled: true,
		RemoteOrigin: "https://site.invalid", Consent: "Approved group",
		AgentFingerprint: strings.Repeat("a", 64), GatewayFingerprint: strings.Repeat("b", 64)})
	require.NoError(t, err)
	person, err := control.SavePerson(ctx, 100, sitecontrol.Person{Name: "Employee", Kind: sitecontrol.Employee, TenantID: tenant.ID,
		Issuer: "https://identity.invalid/realms/test", Subject: "person", Active: true})
	require.NoError(t, err)
	snapshot, err := control.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.NoError(t, control.Acknowledge(ctx, site.ID, sitecontrol.Ack{Version: snapshot.Version, Healthy: true, GroupIDs: []int64{7}}))
	grant, err := control.SaveGrant(ctx, 100, sitecontrol.GrantInput{PersonID: person.ID, SiteID: site.ID, Channel: sitecontrol.Notify,
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour)})
	require.NoError(t, err)
	snapshot, err = control.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.NoError(t, control.Acknowledge(ctx, site.ID, sitecontrol.Ack{Version: snapshot.Version, Healthy: true,
		GroupIDs: []int64{7}, ReadyGrantIDs: []string{grant.ID}}))
	require.NoError(t, db.Create(&Setting{SiteID: site.ID, AppID: app.AppID, TemplateID: app.Templates[0].ID, Enabled: true}).Error)
	provider := newProvider()
	followChecks := 0
	provider.client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/cgi-bin/token":
			return jsonResponse(`{"access_token":"fixture","expires_in":7200}`), nil
		case "/cgi-bin/user/info":
			followChecks++
			return jsonResponse(`{"openid":"test-openid","subscribe":0}`), nil
		default:
			t.Fatal("ineligible delivery attempted external send")
			return nil, nil
		}
	})
	s := service{db: db, control: control, registry: registry, apps: map[string]App{app.AppID: app}, provider: provider}
	delivery := Delivery{SiteID: site.ID, PersonID: person.ID, AlertID: 14, ExpiresAt: now.Add(time.Minute), Attempts: 2}
	status, detail := s.deliver(ctx, delivery)
	require.Equal(t, "suppressed", status)
	require.Equal(t, "公众号尚未绑定", detail)
	require.Zero(t, followChecks)
	code, err := registry.CreateCode(ctx, person.ID, sitecontrol.Notify, app.AppID)
	require.NoError(t, err)
	_, err = registry.Redeem(ctx, code, sitecontrol.Notify, app.AppID, "test-openid")
	require.NoError(t, err)
	status, detail = s.deliver(ctx, delivery)
	require.Equal(t, "suppressed", status)
	require.Equal(t, "未开通公众号告警接收", detail)
	require.NoError(t, db.Create(&Consent{AppID: app.AppID, OpenID: "test-openid", Allowed: true}).Error)
	status, detail = s.deliver(ctx, delivery)
	require.Equal(t, "suppressed", status)
	require.Equal(t, "公众号已取消关注", detail)
	require.Equal(t, 1, followChecks)
	require.NoError(t, db.Model(&Setting{}).Where("site_id = ?", site.ID).Update("template_id", "unknown").Error)
	status, detail = s.deliver(ctx, delivery)
	require.Equal(t, "suppressed", status)
	require.Equal(t, "公众号或模板配置已失效", detail)
	require.Equal(t, 1, followChecks)
}

func TestProviderSendsOnlyApprovedSummaryAndOpaqueReference(t *testing.T) {
	app := testApp()
	openID := "actual-openid"
	deliveryID := key("site", 14, 3, "person")
	provider := newProvider()
	provider.client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "api.weixin.qq.com", r.URL.Host)
		switch r.URL.Path {
		case "/cgi-bin/token":
			return jsonResponse(`{"access_token":"fake","expires_in":7200}`), nil
		case "/cgi-bin/user/info":
			require.Equal(t, openID, r.URL.Query().Get("openid"))
			return jsonResponse(`{"openid":"actual-openid","subscribe":1}`), nil
		case "/cgi-bin/message/template/send":
			require.Equal(t, http.MethodPost, r.Method)
			var payload struct {
				User     string                       `json:"touser"`
				Template string                       `json:"template_id"`
				Dedup    string                       `json:"client_msg_id"`
				Mini     map[string]string            `json:"miniprogram"`
				Data     map[string]map[string]string `json:"data"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			require.Equal(t, openID, payload.User)
			require.Equal(t, deliveryID, payload.Dedup)
			require.Equal(t, "template", payload.Template)
			require.Equal(t, map[string]string{"appid": app.MiniAppID, "pagepath": "pages/alerts/index?ref=opaque"}, payload.Mini)
			require.Len(t, payload.Data, 1)
			require.Equal(t, 20, len([]rune(payload.Data["thing3"]["value"])))
			return jsonResponse(`{"errcode":0,"msgid":17}`), nil
		default:
			t.Fatal("unexpected WeChat endpoint")
			return nil, nil
		}
	})
	ctx := context.Background()
	following, err := provider.following(ctx, app, openID)
	require.NoError(t, err)
	require.True(t, following)
	require.NoError(t, provider.send(ctx, app, app.Templates[0], openID, strings.Repeat("告警", 20), "opaque", deliveryID))
}

func TestOfficialRotationRefreshesProviderToken(t *testing.T) {
	provider := newProvider()
	provider.client.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/cgi-bin/token" {
			if r.URL.Query().Get("secret") == "second" {
				return jsonResponse(`{"access_token":"new","expires_in":7200}`), nil
			}
			return jsonResponse(`{"access_token":"old","expires_in":7200}`), nil
		}
		require.Equal(t, "/cgi-bin/message/template/send", r.URL.Path)
		require.Equal(t, "new", r.URL.Query().Get("access_token"))
		return jsonResponse(`{"errcode":0,"msgid":1}`), nil
	})
	app := testApp()
	_, err := provider.token(t.Context(), app)
	require.NoError(t, err)
	app.secret = "second"
	require.NoError(t, provider.send(t.Context(), app, app.Templates[0], "recipient", "summary", "ref", "delivery"))
}

func TestOfficialChannelUsesCurrentSettingsForOAuth(t *testing.T) {
	db := openDB(t)
	control := sitecontrol.Service{DB: db}
	require.NoError(t, control.Migrate())
	a := api{service{db: db, control: control}}
	settings := sitecontrol.ChannelSettings{Service: control, Channel: sitecontrol.Notify, Defaults: []sitecontrol.ChannelApp{{Enabled: true, AppID: "wx0123456789abcdef", Origin: "https://console.example:2443"}}}
	router := gin.New()
	router.GET("/start", a.withApps(settings, api.start))
	test := func() int {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest("GET", "https://console.example:2443/start?appId=wx0123456789abcdef", nil))
		if rec.Code == 302 {
			u, err := url.Parse(rec.Header().Get("Location"))
			require.NoError(t, err)
			require.Equal(t, "https://console.example:2443/api/site-official/callback", u.Query().Get("redirect_uri"))
		}
		return rec.Code
	}
	require.Equal(t, 302, test())
	settings.Defaults[0].Enabled = false
	require.NotEqual(t, 302, test())
}

func TestOfficialChangesProtectEnabledSites(t *testing.T) {
	db := openDB(t)
	site := Setting{SiteID: uuid.NewString(), AppID: "wx0123456789abcdef", TemplateID: "current", Enabled: true}
	require.NoError(t, db.AutoMigrate(&sitecontrol.Site{}))
	require.NoError(t, db.Create(&sitecontrol.Site{ID: site.SiteID}).Error)
	require.NoError(t, db.Create(&site).Error)
	app := sitecontrol.ChannelApp{AppID: site.AppID, Templates: []Template{{ID: "replacement"}}}
	require.Error(t, checkSiteTemplates(db, site.AppID, app))
	app.Templates = append(app.Templates, Template{ID: site.TemplateID})
	require.NoError(t, checkSiteTemplates(db, site.AppID, app))
	app.AppID = "wx1111111111111111"
	require.Error(t, checkSiteTemplates(db, site.AppID, app))
	require.NoError(t, db.Model(&site).Update("enabled", false).Error)
	require.NoError(t, checkSiteTemplates(db, site.AppID, app))
}
