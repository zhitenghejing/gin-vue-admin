package sitecontrol

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestAutomaticNightingaleConnector exercises both projects' real HTTP codecs,
// certificate checks, state on disk, restart and renewal. It runs only on an
// explicitly selected local test checkout and never reaches a live VPN hub.
func TestAutomaticNightingaleConnector(t *testing.T) {
	dir := os.Getenv("GVA_TEST_N9E_DIR")
	if dir == "" {
		t.Skip("set GVA_TEST_N9E_DIR to the local Nightingale checkout")
	}
	require.True(t, filepath.IsAbs(dir))
	for _, rotate := range []string{"no", "yes"} {
		t.Run("rotate-"+rotate, func(t *testing.T) {
			f := automaticAPI(t)
			site := f.add(t)
			api := f.api
			api.service.Issuer = "https://auth.example.test/realms/gva-local"
			engine := gin.New()
			engine.POST("/api/site-vpn/enroll", api.vpnEnroll)
			engine.POST("/api/site-vpn/renew", func(c *gin.Context) {
				if rotate == "yes" {
					due := time.Now().UTC().Add(time.Hour)
					if api.service.DB.Model(&siteInstallation{}).Where("site_id = ?", site.ID).Update("expires_at", due).Error != nil ||
						api.service.DB.Model(&vpnEnrollment{}).Where("site_id = ?", site.VPNSiteID).Update("expires_at", due).Error != nil {
						c.AbortWithStatus(http.StatusInternalServerError)
						return
					}
				}
				api.vpnRenew(c)
			})
			loop := httptest.NewTLSServer(engine)
			defer loop.Close()
			f.api.service.automation.enrollmentOrigin = loop.URL
			f.api.service.automation.settings = automationConfig{VPNSocket: "/private/vpn.sock", BridgeControlPort: 30445, BridgeIssuerPort: 30446}
			code := f.code(t, site)
			files := t.TempDir()
			caFile, codeFile := filepath.Join(files, "ca.pem"), filepath.Join(files, "code")
			require.NoError(t, os.WriteFile(caFile, []byte(certPEM(loop.Certificate().Raw)), 0600))
			require.NoError(t, os.WriteFile(codeFile, []byte(code), 0600))
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, "go", "test", "./cmd/site-vpn-connector", "-run", "^TestIsolatedGVA$", "-count=1", "-v")
			cmd.Dir = dir
			cmd.Env = append(cmd.Environ(), "N9E_TEST_GVA_ORIGIN="+loop.URL, "N9E_TEST_GVA_CA_FILE="+caFile,
				"N9E_TEST_GVA_CODE_FILE="+codeFile, "N9E_TEST_GVA_FORCE_ROTATION="+rotate)
			out, err := cmd.CombinedOutput()
			require.NoErrorf(t, err, "nightingale integration test: %s", out)
			require.Contains(t, string(out), "--- PASS: TestIsolatedGVA")
			var count int64
			require.NoError(t, api.service.DB.Model(&Audit{}).Where("site_id = ? AND action = ?", site.ID, "site.pair").Count(&count).Error)
			require.EqualValues(t, 1, count)
		})
	}
}

// Site-specific DNS, the control listener and the VPN data path are entirely
// loopback. An empty PATH prevents the real connector from starting OpenVPN.
func TestAutomaticNightingaleEndToEnd(t *testing.T) {
	t.Run("original", func(t *testing.T) { runNightingaleEndToEnd(t, false) })
	t.Run("console-alias", func(t *testing.T) { runNightingaleEndToEnd(t, true) })
}

func runNightingaleEndToEnd(t *testing.T, alias bool) {
	dir := os.Getenv("GVA_TEST_N9E_DIR")
	if dir == "" {
		t.Skip("set GVA_TEST_N9E_DIR to the local Nightingale checkout")
	}
	require.True(t, filepath.IsAbs(dir))
	files, err := os.MkdirTemp("", "gva-it-")
	require.NoError(t, err)
	defer os.RemoveAll(files)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	bin := filepath.Join(files, "connector")
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/site-vpn-connector")
	build.Dir = dir
	output, err := build.CombinedOutput()
	require.NoErrorf(t, err, "%s", output)
	f := automaticAPI(t)
	auth := newLoopbackLogin(t, f)
	issuer, ca := loopbackRealm(t, files, auth)
	f.bindLoopbackIssuer(t, issuer, ca)
	site := f.add(t)
	require.True(t, site.OIDCReady)
	control := f.machines(t)
	a := f.api
	a.service.Issuer = issuer
	engine := gin.New()
	engine.POST("/api/site-vpn/enroll", a.vpnEnroll)
	engine.POST("/api/site-vpn/renew", a.vpnRenew)
	enroll := httptest.NewTLSServer(engine)
	defer enroll.Close()
	f.api.service.automation.enrollmentOrigin = enroll.URL
	f.api.service.automation.controlOrigin = control.URL
	code := f.code(t, site)
	root, socket, ready := filepath.Join(files, "gva.pem"), filepath.Join(files, "c.sock"), filepath.Join(files, "ready")
	require.NoError(t, os.WriteFile(root, []byte(certPEM(enroll.Certificate().Raw)), 0600))
	daemon := exec.CommandContext(ctx, bin)
	daemon.Env = []string{"PATH=" + files, "N9E_SITE_VPN_STATE_DIR=" + filepath.Join(files, "state"), "N9E_SITE_VPN_SOCKET=" + socket,
		"N9E_SITE_VPN_CA_FILE=" + root} // Only trust the isolated TLS fixture. All endpoints must come from pairing.
	require.NoError(t, daemon.Start())
	defer func() { _ = daemon.Process.Kill(); _ = daemon.Wait() }()
	require.Eventually(t, func() bool { _, err := os.Stat(socket); return err == nil }, 6*time.Second, 25*time.Millisecond)
	local := http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}, Timeout: 10 * time.Second}
	defer local.CloseIdleConnections()
	body, err := json.Marshal(map[string]string{"code": code})
	require.NoError(t, err)
	response, err := local.Post("http://connector/pair", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	var result struct{ Error string }
	require.NoError(t, json.NewDecoder(response.Body).Decode(&result))
	_ = response.Body.Close()
	require.Equalf(t, 200, response.StatusCode, "pair failed: %s", result.Error)
	require.NotNil(t, f.current(t).AccessExpiresAt)
	// Separate operator action: install the manually generated TOML only after pairing.
	manual, err := a.service.nativeOIDCTOML(ctx, site.ID, site.LocalOrigin, f.op.ID)
	require.NoError(t, err)
	oidcFile := filepath.Join(files, "manual.toml")
	require.NoError(t, os.WriteFile(oidcFile, []byte(manual), 0600))
	driver := exec.CommandContext(ctx, "go", "test", "./center/siteaccess", "-run", "^TestIsolatedNightingale$", "-count=1", "-v")
	driver.Dir = dir
	driver.Env = append(driver.Environ(), "N9E_TEST_N9E_SOCKET="+socket, "N9E_TEST_N9E_OIDC_FILE="+oidcFile, "N9E_TEST_N9E_BIND=127.0.0.1:0", "N9E_TEST_N9E_ISSUER_CA_FILE="+ca, "N9E_TEST_N9E_READY_FILE="+ready)
	var logs bytes.Buffer
	driver.Stdout, driver.Stderr = &logs, &logs
	require.NoError(t, driver.Start())
	done := make(chan error, 1)
	go func() { done <- driver.Wait(); close(done) }()
	defer func() { cancel(); <-done }()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var upstream string
	for upstream == "" {
		select {
		case err := <-done:
			t.Fatalf("nightingale stopped before ready: %v %s", err, logs.String())
		case <-ctx.Done():
			t.Fatal("Nightingale integration timeout")
		case <-ticker.C:
			data, _ := os.ReadFile(ready)
			upstream = strings.TrimSpace(string(data))
		}
	}
	host, _, err := net.SplitHostPort(upstream)
	require.NoError(t, err)
	require.True(t, net.ParseIP(host).IsLoopback())
	settings := a.service.automation
	settings.settings = automationConfig{GatewayControlOrigin: control.URL, IngressPort: 8443, OIDCRootCAFile: ca}
	settings.dial = func(ctx context.Context, _, addr string) (net.Conn, error) {
		if addr != site.TunnelAddress+":8443" {
			return nil, ErrDenied
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", upstream)
	}
	manager := newGatewayManager(a.service, "mfa")
	if alias {
		settings.settings.BrowserSites = map[string]browserSite{site.ID: {Label: "hosp-a", ConsoleAuth: true}}
		manager.consoleACR = "company-password"
		site.RemoteOrigin = settings.browserOrigin(site)
		id := "gva-site-gateway-" + site.ID
		entry, ok := f.clients.Load(id)
		require.True(t, ok)
		client := entry.(testRegistration)
		client.RedirectURIs = []string{site.RemoteOrigin + "/access/callback"}
		f.clients.Store(id, client)
	}
	defer manager.close()
	require.NoError(t, manager.refresh(ctx))
	require.Eventually(t, func() bool {
		state, err := siteByID(a.service.DB, site.ID)
		return err == nil && state.Healthy && state.ReadyVersion >= site.Version && state.GatewayHealthy
	}, 15*time.Second, 50*time.Millisecond)
	require.Equal(t, http.StatusSeeOther, startRequest(t, manager, site.RemoteOrigin).Code)
	auth.exerciseLaunch(t, f, site, manager)
	require.NoError(t, os.Remove(ready))
	err = <-done
	require.NoErrorf(t, err, "%s", logs.String())
	require.Contains(t, logs.String(), "--- PASS: TestIsolatedNightingale")
}

func loopbackRealm(t *testing.T, files string, auth http.Handler) (string, string) {
	t.Helper()
	cfg := vpnConfigForTest(t, nil)
	signer, err := loadSiteCertificateIssuer(cfg.CACertFile, cfg.CAKeyFile)
	require.NoError(t, err)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	now := time.Now().UTC()
	crt, _, err := signer.leaf("localhost", &key.PublicKey, now, now.Add(time.Hour), "localhost", "127.0.0.1")
	require.NoError(t, err)
	pair, err := tls.X509KeyPair([]byte(crt), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}))
	require.NoError(t, err)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/realms/gva-local/.well-known/openid-configuration" {
			auth.ServeHTTP(w, r)
			return
		}
		realm := "https://" + r.Host + "/realms/gva-local"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": realm, "authorization_endpoint": realm + "/protocol/openid-connect/auth", "token_endpoint": realm + "/token", "jwks_uri": realm + "/certs", "userinfo_endpoint": realm + "/userinfo"})
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
	server.StartTLS()
	t.Cleanup(server.Close)
	ca := filepath.Join(files, "issuer.pem")
	require.NoError(t, os.WriteFile(ca, []byte(certPEM(signer.ca.Raw)), 0600))
	return strings.Replace(server.URL, "127.0.0.1", "localhost", 1) + "/realms/gva-local", ca
}
