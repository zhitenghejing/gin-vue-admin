package sitebridge

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestFixedHubEndpoints(t *testing.T) {
	cfg := VPN{Subnet: netip.MustParsePrefix("10.12.0.0/24"), Port: 8443, ControlPort: 30445, IssuerPort: 30446}
	for _, ip := range []string{"10.12.0.0", "10.12.0.1", "10.12.0.255", "10.12.1.3", "127.0.0.1", "203.0.113.4"} {
		require.False(t, cfg.allowed(netip.MustParseAddr(ip)))
	}
	require.True(t, cfg.allowed(netip.MustParseAddr("10.12.0.2")))
	require.True(t, cfg.allowed(netip.MustParseAddr("10.12.0.254")))
	for _, port := range []int{-1, 65536, cfg.Port, cfg.ControlPort, cfg.IssuerPort} {
		cfg.AlertPort = port
		_, err := StartVPN(t.Context(), cfg)
		require.ErrorIs(t, err, errConfig)
	}
	cfg.AlertPort = 0
	cfg.IssuerPort = cfg.ControlPort
	_, err := StartVPN(t.Context(), cfg)
	require.Error(t, err)
}

func TestPrivateAlertListener(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "alerts.sock")
	require.NoError(t, os.Chmod(dir, 0755))
	_, err := ListenAlerts(path)
	require.ErrorIs(t, err, errConfig)
	require.NoError(t, os.Chmod(dir, 0700))
	_, err = ListenAlerts(filepath.Join(dir, "issuer.sock"))
	require.ErrorIs(t, err, errConfig)
	ln, err := ListenAlerts(path)
	require.NoError(t, err)
	defer ln.Close()
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	_, err = ListenAlerts(path)
	require.ErrorIs(t, err, errConfig)
}

func TestHostCompanyIssuer(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0700))
	host := Host{Dir: dir, Control: "127.0.0.1:30445", Issuer: "https://auth.example.test/realms/gva"}
	stop, err := StartHost(t.Context(), host)
	require.NoError(t, err)
	stop()
	for _, suffix := range []string{"-other", "/account", "?redirect=1", "#fragment"} {
		invalid := host
		invalid.Issuer += suffix
		_, err := StartHost(t.Context(), invalid)
		require.ErrorIs(t, err, errConfig)
	}
}

func TestHostTLSIsEndToEndAndRequiresExpectedServerName(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	root := x509.NewCertPool()
	root.AddCert(server.Certificate())
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0700))
	host := Host{Dir: dir, Control: server.Listener.Addr().String(), Issuer: server.URL + "/realms/gva-local"}
	stop, err := StartHost(t.Context(), host)
	require.NoError(t, err)
	defer stop()
	path := filepath.Join(dir, "issuer.sock")
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	check := func(socket, serverName string) error {
		conn, err := net.DialTimeout("unix", filepath.Join(dir, socket), time.Second)
		if err != nil {
			return err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		secure := tls.Client(conn, &tls.Config{MinVersion: tls.VersionTLS12, ServerName: serverName, RootCAs: root})
		if err = secure.Handshake(); err != nil {
			return err
		}
		_, err = io.WriteString(secure, "GET / HTTP/1.0\r\n\r\n")
		if err != nil {
			return err
		}
		res, err := io.ReadAll(secure)
		if err == nil {
			require.Contains(t, string(res), "204 No Content")
		}
		return err
	}
	require.NoError(t, check("control.sock", "127.0.0.1"))
	// The shared test certificate also covers example.com. The issuer
	// route must refuse it before any TLS handshake with the upstream.
	require.NoError(t, server.Certificate().VerifyHostname("example.com"))
	require.Error(t, check("issuer.sock", "example.com"))
	require.Error(t, check("issuer.sock", "127.0.0.1"))
	stop()
	require.NoFileExists(t, path)
}

func TestHostIgnoresNoOtherProxyOrSocket(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0700))
	host := Host{Dir: dir, Control: "127.0.0.1:30445", Issuer: "https://auth.example.test/realms/gva-local", HTTPProxy: "http://external.example.test:9000"}
	_, err := StartHost(t.Context(), host)
	require.Error(t, err)
	host.HTTPProxy = ""
	path := filepath.Join(dir, "control.sock")
	require.NoError(t, os.WriteFile(path, []byte("prior"), 0600))
	_, err = StartHost(t.Context(), host)
	require.Error(t, err)
	require.FileExists(t, path)
}

func TestHostIssuerThroughFixedLoopbackProxy(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com" || r.TLS == nil || r.TLS.ServerName != r.Host {
			http.Error(w, "wrong issuer", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "example.com:443" || r.URL.Host != r.Host {
			http.Error(w, "not permitted", http.StatusForbidden)
			return
		}
		up, err := net.DialTimeout("tcp", server.Listener.Addr().String(), time.Second)
		if err != nil {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		defer up.Close()
		client, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer client.Close()
		_, _ = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n")
		pipe(client, up)
	}))
	defer proxy.Close()
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0700))
	host := Host{Dir: dir, Control: server.Listener.Addr().String(), Issuer: "https://example.com/realms/gva-local", HTTPProxy: proxy.URL}
	stop, err := StartHost(t.Context(), host)
	require.NoError(t, err)
	defer stop()
	conn, err := net.DialTimeout("unix", filepath.Join(dir, "issuer.sock"), time.Second)
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	tunnel := tls.Client(conn, &tls.Config{MinVersion: tls.VersionTLS12, ServerName: "example.com", RootCAs: roots})
	require.NoError(t, tunnel.HandshakeContext(t.Context()))
	_, err = io.WriteString(tunnel, "GET /realms/gva-local HTTP/1.0\r\nHost: example.com\r\n\r\n")
	require.NoError(t, err)
	data, err := io.ReadAll(tunnel)
	require.NoError(t, err)
	require.Contains(t, string(data), "204 No Content")
}
