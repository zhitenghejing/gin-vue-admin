package sitecontrol

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func idpDiscovery(t *testing.T) (string, string) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/realms/gva-local/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		realm := "https://" + r.Host + "/realms/gva-local"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": realm, "authorization_endpoint": realm + "/authorize", "token_endpoint": realm + "/token", "jwks_uri": realm + "/certs", "userinfo_endpoint": realm + "/userinfo"})
	}))
	t.Cleanup(server.Close)
	ca := filepath.Join(t.TempDir(), "issuer.crt")
	require.NoError(t, os.WriteFile(ca, []byte(certPEM(server.Certificate().Raw)), 0600))
	return server.URL + "/realms/gva-local", ca
}

func mutualTLS(t *testing.T, handler http.Handler, ca, cert string, key *ecdsa.PrivateKey) *httptest.Server {
	t.Helper()
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	pair, err := tls.X509KeyPair([]byte(cert), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}))
	require.NoError(t, err)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM([]byte(ca)))
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func (f *autoFixture) machines(t *testing.T) *httptest.Server {
	t.Helper()
	a := f.api
	engine := gin.New()
	agent := engine.Group("/api/site-control/agent", a.machineAuth(false))
	agent.GET("/snapshot", a.snapshot)
	agent.POST("/ack", a.acknowledge)
	gw := engine.Group("/api/site-control/gateway", a.machineAuth(true))
	gw.POST("/health", a.gatewayHealth)
	gw.POST("/consume", a.consume)
	gw.POST("/check", a.check)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	now := time.Now().UTC()
	cert, _, err := a.certIssuer.leaf("control", &key.PublicKey, now, now.Add(24*time.Hour), "control.example.test", "127.0.0.1")
	require.NoError(t, err)
	return mutualTLS(t, engine, certPEM(a.certIssuer.ca.Raw), cert, key)
}

func startRequest(t *testing.T, gateway http.Handler, origin string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/access/start?launch=demo-launch-value-long-enough", nil)
	req.Host = strings.TrimPrefix(origin, "https://")
	gateway.ServeHTTP(rec, req)
	return rec
}

func TestAutomaticGatewayCustomPublicPort(t *testing.T) {
	f := automaticAPI(t)
	a := f.api.service.automation
	a.settings.PublicPort = 21443
	site := f.add(t)
	u, err := url.Parse(site.RemoteOrigin)
	require.NoError(t, err)
	require.Equal(t, "21443", u.Port())
	client, ok := f.clients.Load("gva-site-gateway-" + site.ID)
	require.True(t, ok)
	require.Equal(t, []string{site.RemoteOrigin + "/access/callback"}, client.(testRegistration).RedirectURIs)
	req, _ := installRequest(t, f.code(t, site))
	var paired pairReply
	f.call(t, "site-vpn/enroll", req, &paired)
	block, _ := pem.Decode([]byte(paired.SiteAccess.IngressCertPem))
	require.NotNil(t, block)
	leaf, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	require.Equal(t, []string{u.Hostname()}, leaf.DNSNames)
	a.settings.PublicPort = 443
	require.Equal(t, u.Hostname(), a.gatewayHost(site.ID))
}

func TestBrowserSiteIsolation(t *testing.T) {
	id := "78a4caad-a5fc-4a5c-8555-80988e073d93"
	other := "78a4caad-a5fc-4a5c-8555-80988e073d94"
	a := &siteAutomation{domain: "sites.example.org"}
	a.settings.BrowserSites = map[string]browserSite{id: {Label: "hosp-a", ConsoleAuth: true}}
	require.True(t, validBrowserSites(a.settings.BrowserSites))
	require.Equal(t, "https://hosp-a.sites.example.org", a.browserOrigin(Site{ID: id, RemoteOrigin: "https://" + a.gatewayHost(id)}))
	require.Equal(t, "https://"+a.gatewayHost(other), a.browserOrigin(Site{ID: other, RemoteOrigin: "https://" + a.gatewayHost(other)}))
	require.Equal(t, "https://manual.example.org", a.browserOrigin(Site{ID: id, RemoteOrigin: "https://manual.example.org"}))
	for _, label := range []string{"hosp-a", "UPPER", "n9e-test", "test.net", "bad/", "bad-", ""} {
		a.settings.BrowserSites[other] = browserSite{Label: label}
		require.False(t, validBrowserSites(a.settings.BrowserSites))
	}
}

func TestAutomaticGatewayOnlyServesPairedHostAndReconcilesAfterRenewal(t *testing.T) {
	t.Run("default", func(t *testing.T) { exerciseGatewayHost(t, false) })
	t.Run("alias", func(t *testing.T) { exerciseGatewayHost(t, true) })
}

func exerciseGatewayHost(t *testing.T, alias bool) {
	f := automaticAPI(t)
	site := f.add(t)
	issuer, ca := idpDiscovery(t)
	control := f.machines(t)
	req, keys := installRequest(t, f.code(t, site))
	a := f.api.service.automation
	a.settings = automationConfig{GatewayControlOrigin: control.URL, IngressPort: 8443, OIDCRootCAFile: ca}
	var upstream atomic.Value
	a.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != site.TunnelAddress+":8443" {
			return nil, fmt.Errorf("unexpected destination")
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", upstream.Load().(string))
	}
	service := f.api.service
	service.Issuer = issuer
	manager := newGatewayManager(service, "mfa")
	browserOrigin, expectedACR := site.RemoteOrigin, "mfa"
	if alias {
		manager.consoleACR = "company-password"
		a.settings.BrowserSites = map[string]browserSite{site.ID: {Label: "hosp-a", ConsoleAuth: true}}
		browserOrigin = "https://hosp-a." + a.domain
		expectedACR = manager.consoleACR
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	defer manager.close()
	require.NoError(t, manager.refresh(ctx))
	require.Equal(t, 404, startRequest(t, manager, browserOrigin).Code)
	var paired pairReply
	f.call(t, "site-vpn/enroll", req, &paired)
	delete(req, "code")
	req["renewalToken"] = paired.RenewalToken
	var previous *managedGateway
	for turn := 0; turn < 2; turn++ {
		if turn == 1 {
			require.NoError(t, service.DB.Model(&siteInstallation{}).Where("site_id = ?", site.ID).Update("expires_at", time.Now().UTC().Add(time.Hour)).Error)
			f.call(t, "site-vpn/renew", req, &paired)
		}
		count := atomic.Int32{}
		night := mutualTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/site/v17/health" || r.TLS.PeerCertificates[0].Subject.CommonName != "gva-ingress-"+site.ID {
				http.NotFound(w, r)
				return
			}
			count.Add(1)
			w.WriteHeader(http.StatusNoContent)
		}), paired.SiteAccess.IngressCaPem, paired.SiteAccess.IngressCertPem, keys["ingressCsrPem"])
		upstream.Store(night.Listener.Addr().String())
		require.NoError(t, manager.refresh(ctx))
		active := manager.lookup(strings.TrimPrefix(browserOrigin, "https://"))
		require.NotNil(t, active)
		if previous != nil {
			require.NotEqual(t, previous.fingerprint, active.fingerprint)
			require.Same(t, previous.server, active.server, "same-key rotation keeps the gateway's flow and session store")
		}
		previous = active
		start := startRequest(t, manager, browserOrigin)
		require.Equal(t, http.StatusSeeOther, start.Code)
		redirect, err := url.Parse(start.Header().Get("Location"))
		require.NoError(t, err)
		require.Equal(t, "gva-site-gateway-"+site.ID, redirect.Query().Get("client_id"))
		require.Equal(t, browserOrigin+"/access/callback", redirect.Query().Get("redirect_uri"))
		require.Equal(t, expectedACR, redirect.Query().Get("acr_values"))
		if alias {
			require.Equal(t, 404, startRequest(t, manager, site.RemoteOrigin).Code)
		}
		for _, foreign := range []string{"https://foreign.example.test", browserOrigin + ".evil.test", browserOrigin + ":80"} {
			require.Equal(t, 404, startRequest(t, manager, foreign).Code)
		}
		require.Eventually(t, func() bool {
			record, err := siteByID(service.DB, site.ID)
			return err == nil && record.GatewayHealthy && count.Load() > 0
		}, 3*time.Second, 20*time.Millisecond)
		night.Close()
	}
	require.NoError(t, service.DB.Model(&siteInstallation{}).Where("site_id = ?", site.ID).Update("expires_at", time.Now().UTC().Add(-time.Minute)).Error)
	require.NoError(t, manager.refresh(ctx))
	require.Equal(t, 404, startRequest(t, manager, browserOrigin).Code)
}

func TestAutomaticSetupRequiresConstrainedListenersAndMatchingCA(t *testing.T) {
	f := automaticAPI(t)
	a := f.api
	ca := a.certIssuer
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	cert, _, err := ca.leaf("control", &key.PublicKey, time.Now(), time.Now().Add(30*24*time.Hour), "control.example.test", "127.0.0.1")
	require.NoError(t, err)
	files := t.TempDir()
	certPath := filepath.Join(files, "control.crt")
	require.NoError(t, os.WriteFile(certPath, []byte(cert), 0600))
	t.Setenv("GVA_SITE_CONTROL_TLS_CERT_FILE", certPath)
	t.Setenv("GVA_SITE_CONTROL_TLS_BIND", "127.0.0.1:30445")
	valid := automationConfig{PublicDomain: "sites.example.test", GatewayListen: "127.0.0.1:30801", ControlOrigin: "https://control.example.test:30445", GatewayControlOrigin: "https://127.0.0.1:30445", IngressPort: 8443}
	file := filepath.Join(files, "automation.json")
	load := func(cfg automationConfig) (*siteAutomation, error) {
		raw, err := json.Marshal(cfg)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(file, raw, 0600))
		return loadSiteAutomation(file, a.vpn, ca, "https://console.example.test/api/admin/auth/callback")
	}
	cfg, err := load(valid)
	require.NoError(t, err)
	require.Equal(t, valid.PublicDomain, cfg.domain)
	require.Equal(t, "https://console.example.test", cfg.enrollmentOrigin)
	require.Equal(t, valid.ControlOrigin, cfg.controlOrigin)
	bridge := valid
	bridge.VPNSocket = filepath.Join(files, "vpn.sock")
	withBridge, err := load(bridge)
	require.NoError(t, err)
	require.Equal(t, 30445, withBridge.settings.BridgeControlPort)
	require.Equal(t, 30446, withBridge.settings.BridgeIssuerPort)
	for _, change := range []func(*automationConfig){
		func(c *automationConfig) { c.PublicDomain = "https://x.test" },
		func(c *automationConfig) { c.PublicDomain = "127.0.0.1" },
		func(c *automationConfig) { c.GatewayListen = "0.0.0.0:443" },
		func(c *automationConfig) { c.ControlOrigin = "http://control.example.test" },
		func(c *automationConfig) { c.ControlOrigin = "https://wrong.example.test" },
		func(c *automationConfig) { c.GatewayControlOrigin = "https://127.0.0.1:32700" },
		func(c *automationConfig) { c.IngressPort = 0 },
		func(c *automationConfig) { c.VPNSocket = "../control.sock" },
		func(c *automationConfig) { c.BridgeIssuerPort = 30455 },
		func(c *automationConfig) { c.VPNSocket = bridge.VPNSocket; c.BridgeIssuerPort = 30445 },
		func(c *automationConfig) { c.VPNSocket = bridge.VPNSocket; c.BridgeControlPort = 8443 },
	} {
		c := valid
		change(&c)
		_, err := load(c)
		require.Error(t, err, "%+v", c)
	}
}

func TestAutomaticChannelCredentialsAreBoundToTenantAndChannel(t *testing.T) {
	f := automaticAPI(t)
	site := f.add(t)
	paired, _ := f.pair(t, site)
	issuer, ca := idpDiscovery(t)
	control := f.machines(t)
	service := f.api.service
	service.Issuer = issuer
	service.automation.settings = automationConfig{GatewayControlOrigin: control.URL, IngressPort: 8443, OIDCRootCAFile: ca}
	service.automation.dial = func(context.Context, string, string) (net.Conn, error) { return nil, ErrUnavailable }
	manager := newGatewayManager(service, "mfa")
	defer manager.close()
	require.NoError(t, manager.refresh(t.Context()))
	site = f.current(t)
	_, ok := manager.channel(site, Mobile)
	require.False(t, ok)
	site.MobileEnabled, site.NotifyEnabled = true, true
	mobile, ok := manager.channel(site, Mobile)
	require.True(t, ok)
	notify, ok := manager.channel(site, Notify)
	require.True(t, ok)
	require.Equal(t, paired.SiteAccess.MobileKey, base64.RawURLEncoding.EncodeToString(mobile.Key))
	require.Equal(t, paired.SiteAccess.NotifyKey, base64.RawURLEncoding.EncodeToString(notify.Key))
	require.NotEqual(t, mobile.Client.Transport.(*http.Transport).TLSClientConfig.Certificates[0].Certificate[0], notify.Client.Transport.(*http.Transport).TLSClientConfig.Certificates[0].Certificate[0])
	_, ok = manager.channel(site, Web)
	require.False(t, ok)
	site.TenantID = "wrong"
	_, ok = manager.channel(site, Mobile)
	require.False(t, ok)
}

func TestAutomaticStatusShowsOperatorOnlyDeploymentTargets(t *testing.T) {
	f := automaticAPI(t)
	site := f.add(t)
	cfg := f.api.vpn
	cfg.RemoteHost, cfg.RemotePort, cfg.Protocol = "192.168.50.22", 31948, "udp"
	f.api.service.automation.settings = automationConfig{VPNSocket: "/private/vpn.sock", BridgeControlPort: 30455, BridgeIssuerPort: 30456}
	var status map[string]any
	f.call(t, "site-control/vpn/status?siteId="+site.VPNSiteID, nil, &status)
	require.Equal(t, "192.168.50.22:31948/udp", status["endpoint"])
	require.Equal(t, true, status["privateEndpoint"])
	require.Equal(t, "10.10.12.1:30455", status["controlTarget"])
	require.Equal(t, "10.10.12.1:30456", status["issuerTarget"])
	f.api.service.automation.settings = automationConfig{}
	cfg.RemoteHost = "vpn.example.test"
	status = nil
	f.call(t, "site-control/vpn/status?siteId="+site.VPNSiteID, nil, &status)
	require.NotContains(t, status, "privateEndpoint")
	require.NotContains(t, status, "controlTarget")
	require.NotContains(t, status, "issuerTarget")
}
