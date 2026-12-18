package sitecontrol

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/config"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type testRegistration struct {
	FlowOverrides map[string]string `json:"authenticationFlowBindingOverrides"`
	Attributes    map[string]string `json:"attributes"`
	ClientID      string            `json:"clientId"`
	RedirectURIs  []string          `json:"redirectUris"`
	Secret        string            `json:"secret"`
}

type autoFixture struct {
	api      API
	engine   *gin.Engine
	op       Actor
	engineer Person
	tenant   Tenant
	clients  sync.Map
}

func automaticAPI(t *testing.T) *autoFixture {
	t.Helper()
	fixture := &autoFixture{}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/realms/test/.well-known/openid-configuration":
			issuer := "http://" + r.Host + "/realms/test"
			_ = json.NewEncoder(w).Encode(map[string]string{"issuer": issuer, "authorization_endpoint": issuer + "/auth", "token_endpoint": issuer + "/protocol/openid-connect/token"})
		case "/realms/test/protocol/openid-connect/token":
			_, _ = w.Write([]byte(`{"access_token":"test","expires_in":300}`))
		case "/realms/test/clients-registrations/default":
			var client testRegistration
			if json.NewDecoder(r.Body).Decode(&client) != nil || r.Header.Get("Authorization") != "Bearer test" {
				w.WriteHeader(403)
				return
			}
			fixture.clients.Store(client.ClientID, client)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(client)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.Close)
	priorDB, priorIdentity, priorJWT := global.GVA_DB, global.GVA_CONFIG.Identity, global.GVA_CONFIG.JWT
	t.Cleanup(func() {
		global.GVA_DB, global.GVA_CONFIG.Identity, global.GVA_CONFIG.JWT = priorDB, priorIdentity, priorJWT
	})
	t.Setenv("GVA_IDENTITY_HTTP_PROXY", "")
	t.Setenv("GVA_IDENTITY_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("x"), 32)))
	global.GVA_CONFIG.JWT.SigningKey = strings.Repeat("j", 32)
	global.GVA_CONFIG.Identity = config.Identity{Enabled: true, Issuer: provider.URL + "/realms/test", AllowLoopbackHTTP: true, ClientID: "console", ClientSecret: "secret", ServiceClientID: "service", ServiceClientSecret: "secret", RedirectURL: "https://example.test/callback", FrontendURL: "https://example.test", LogoutRedirectURL: "https://example.test"}
	s := openService(t)
	global.GVA_DB = s.DB
	s.Issuer = testIssuer
	vpn := vpnConfigForTest(t, nil)
	vpn.managed = &vpnManagedCCD{dir: t.TempDir(), subnet: netip.MustParsePrefix("10.10.12.0/24")}
	signing := vpnConfigForTest(t, nil)
	ca, err := loadSiteCertificateIssuer(signing.CACertFile, signing.CAKeyFile)
	require.NoError(t, err)
	s.automation = &siteAutomation{vpn: vpn, domain: "sites.example.test", issuer: ca, controlOrigin: "https://control.example.test", enrollmentOrigin: "https://console.example.test:8443"}
	engineer, op := newEngineer(t, s)
	fixture.engineer = engineer
	fixture.op = op
	fixture.tenant, err = s.SaveTenant(t.Context(), op.ID, Tenant{Name: "Example"})
	require.NoError(t, err)
	a := API{service: s, admins: operatorPolicy{users: map[uint]bool{op.ID: true}}, vpn: vpn, certIssuer: ca}
	fixture.api = a
	engine := gin.New()
	engine.POST("/api/site-vpn/enroll", a.vpnEnroll)
	engine.POST("/api/site-vpn/renew", a.vpnRenew)
	group := engine.Group("/api/site-control", func(c *gin.Context) {
		c.Set("claims", &request.CustomClaims{BaseClaims: request.BaseClaims{ID: op.ID, AuthorityId: op.authorityID}, SessionID: op.SessionID})
	})
	group.POST("/site", a.site)
	group.POST("/site/oidc", a.provisionSiteOIDC)
	group.POST("/site/oidc/native", a.nativeOIDC)
	group.GET("/site/oidc", a.downloadSiteOIDC)
	group.GET("/vpn/status", a.getVPNStatus)
	group.POST("/vpn/code", a.createVPNCode)
	group.GET("/overview", a.overview)
	fixture.engine = engine
	return fixture
}

func (f *autoFixture) call(t *testing.T, path string, input, output any) int {
	t.Helper()
	body, err := json.Marshal(input)
	require.NoError(t, err)
	method := http.MethodPost
	if input == nil {
		method = http.MethodGet
	}
	req := httptest.NewRequest(method, "/api/"+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.engine.ServeHTTP(rec, req)
	require.Equal(t, 200, rec.Code)
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	var envelope struct {
		Code int
		Data json.RawMessage
		Msg  string
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
	if path == "site-vpn/enroll" || path == "site-vpn/renew" {
		for _, field := range []string{"clientId", "clientSecret", "lanClientId", "lanClientSecret"} {
			require.Falsef(t, bytes.Contains(envelope.Data, []byte(`"`+field+`"`)), "leaked %s on %s", field, path)
		}
	}
	if output != nil {
		require.Zerof(t, envelope.Code, "path %s: %s", path, envelope.Msg)
		require.NoError(t, json.Unmarshal(envelope.Data, output))
	}
	return envelope.Code
}

func (f *autoFixture) add(t *testing.T) Site {
	t.Helper()
	var site Site
	f.call(t, "site-control/site", SiteInput{TenantID: f.tenant.ID, Name: "Local n9e", AutoConnect: true, LocalOrigin: "http://192.168.0.30:17000", Consent: "approved"}, &site)
	return site
}

func TestAutomaticSiteOnlyRegistersGateway(t *testing.T) {
	f := automaticAPI(t)
	site := f.add(t)
	require.True(t, site.OIDCReady)
	v, ok := f.clients.Load("gva-site-gateway-" + site.ID)
	require.True(t, ok)
	require.Equal(t, []string{site.RemoteOrigin + "/access/callback"}, v.(testRegistration).RedirectURIs)
	f.clients.Range(func(key, _ any) bool {
		require.Equal(t, "gva-site-gateway-"+site.ID, key)
		return true
	})
	var row siteOIDC
	require.NoError(t, f.api.service.DB.First(&row).Error)
	require.Empty(t, row.LANSecret)
	require.Empty(t, row.NightSecret)
	var overview Overview
	f.call(t, "site-control/overview", nil, &overview)
	require.Len(t, overview.Sites, 1)
	require.Equal(t, site.VPNSiteID, overview.Sites[0].VPNSiteID)
	require.True(t, overview.Sites[0].AutoConnect)
	require.Empty(t, overview.Sites[0].GatewayFingerprint)
	require.Empty(t, overview.Sites[0].AgentFingerprint)
}
