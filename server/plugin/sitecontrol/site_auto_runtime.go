package sitecontrol

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/internal/sitebridge"
	"go.uber.org/zap"
)

var configuredGateways atomic.Pointer[gatewayManager]

// Derive the public enrollment URL only from the administrator's HTTPS
// callback. A browser Host header and the private mTLS listener are not
// trusted or usable as the connector's initial entry point.
func enrollmentOrigin(callback string) string {
	u, err := canonicalHTTPS(callback)
	if err != nil || !strings.HasSuffix(u.Path, "/admin/auth/callback") {
		return ""
	}
	return publicOrigin(u)
}

// Never use the incoming Host header to construct an OAuth callback.
func configuredOrigin(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	u, err := canonicalHTTPS(value)
	if err != nil || u.Path != "" || value != "https://"+u.Host {
		return ""
	}
	return publicOrigin(u)
}

func publicOrigin(u *url.URL) string {
	if !vpnHostValid(u.Hostname()) || strings.HasSuffix(u.Host, ":") {
		return ""
	}
	if p := u.Port(); p != "" {
		port, err := strconv.ParseUint(p, 10, 16)
		if err != nil || port == 0 || strconv.FormatUint(port, 10) != p {
			return ""
		}
	}
	return "https://" + strings.ToLower(u.Host)
}

// The first usable address of the full tunnel subnet belongs to the hub.
// A delegated allocation pool is not a routing boundary. Never take these
// destinations from a client request, site LAN address or VPN public endpoint.
func (a *siteAutomation) bridgeTargets() (subnet, control, issuer string) {
	if a.settings.VPNSocket == "" {
		return "", "", ""
	}
	prefix := a.vpn.managed.subnet
	hub := prefix.Addr().Next().String()
	return prefix.String(), net.JoinHostPort(hub, strconv.Itoa(a.settings.BridgeControlPort)), net.JoinHostPort(hub, strconv.Itoa(a.settings.BridgeIssuerPort))
}

func loadSiteAutomation(file string, vpn *vpnConfig, signer *siteCertificateIssuer, callback string) (*siteAutomation, error) {
	if file == "" {
		return nil, nil
	}
	if !filepath.IsAbs(file) || vpn == nil || vpn.managed == nil || !signer.available() || time.Until(signer.ca.NotAfter) <= vpnRenewWindow {
		return nil, errAutoDisabled
	}
	input, err := os.Open(file)
	if err != nil {
		return nil, errAutoDisabled
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 16<<10 {
		return nil, errAutoDisabled
	}
	var cfg automationConfig
	dec := json.NewDecoder(input)
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errAutoDisabled
	}
	if !validBrowserSites(cfg.BrowserSites) {
		return nil, errAutoDisabled
	}
	bind, err := netip.ParseAddrPort(cfg.GatewayListen)
	if err != nil || !bind.Addr().IsLoopback() || bind.Port() < 1024 || !vpnHostValid(cfg.PublicDomain) || !strings.Contains(cfg.PublicDomain, ".") ||
		len(cfg.PublicDomain) > 216 || strings.ToLower(cfg.PublicDomain) != cfg.PublicDomain || net.ParseIP(cfg.PublicDomain) != nil ||
		cfg.IngressPort < 1 || cfg.IngressPort > 65535 || cfg.OIDCRootCAFile != "" && !filepath.IsAbs(cfg.OIDCRootCAFile) ||
		cfg.VPNSocket != "" && (!filepath.IsAbs(cfg.VPNSocket) || filepath.Base(cfg.VPNSocket) != "vpn.sock") {
		return nil, errAutoDisabled
	}
	if cfg.VPNSocket != "" {
		if cfg.BridgeControlPort == 0 {
			cfg.BridgeControlPort = 30445
		}
		if cfg.BridgeIssuerPort == 0 {
			cfg.BridgeIssuerPort = 30446
		}
		if cfg.BridgeControlPort < 1 || cfg.BridgeControlPort > 65535 || cfg.BridgeIssuerPort < 1 || cfg.BridgeIssuerPort > 65535 ||
			cfg.BridgeControlPort == cfg.BridgeIssuerPort || cfg.BridgeControlPort == cfg.IngressPort || cfg.BridgeIssuerPort == cfg.IngressPort {
			return nil, errAutoDisabled
		}
	} else if cfg.BridgeControlPort != 0 || cfg.BridgeIssuerPort != 0 {
		return nil, errAutoDisabled
	}
	// Both machine URLs must be served by the configured GVA certificate.
	// The gateway talks only to the very listener this process owns.
	machine := strings.TrimSpace(os.Getenv("GVA_SITE_CONTROL_TLS_BIND"))
	if cfg.GatewayControlOrigin != "https://"+machine || cfg.GatewayListen == machine {
		return nil, errAutoDisabled
	}
	raw, err := os.ReadFile(os.Getenv("GVA_SITE_CONTROL_TLS_CERT_FILE"))
	if err != nil {
		return nil, errAutoDisabled
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errAutoDisabled
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, errAutoDisabled
	}
	roots := x509.NewCertPool()
	roots.AddCert(signer.ca)
	for _, origin := range []string{cfg.ControlOrigin, cfg.GatewayControlOrigin} {
		u, err := url.Parse(origin)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || origin != "https://"+u.Host || strings.HasSuffix(u.Host, ":") || !vpnHostValid(u.Hostname()) {
			return nil, errAutoDisabled
		}
		if p := u.Port(); p != "" {
			if port, err := strconv.ParseUint(p, 10, 16); err != nil || port == 0 {
				return nil, errAutoDisabled
			}
		}
		if _, err = cert.Verify(x509.VerifyOptions{Roots: roots, DNSName: u.Hostname()}); err != nil {
			return nil, errAutoDisabled
		}
	}
	a := &siteAutomation{vpn: vpn, domain: cfg.PublicDomain, controlOrigin: cfg.ControlOrigin, issuer: signer, settings: cfg,
		enrollmentOrigin: enrollmentOrigin(callback)}
	if cfg.VPNSocket != "" {
		a.dial = a.dialViaHub
	}
	return a, nil
}

// A VPN running in a different network namespace receives only a validated
// tunnel IPv4 address. The hub fixes the destination port. TLS remains end to end.
func (a *siteAutomation) dialViaHub(ctx context.Context, network, address string) (net.Conn, error) {
	dst, err := netip.ParseAddrPort(address)
	if err != nil || network != "tcp" || !dst.Addr().Is4() || int(dst.Port()) != a.settings.IngressPort || !a.vpn.managed.canAllocate(dst.Addr()) {
		return nil, ErrDenied
	}
	conn, err := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "unix", a.settings.VPNSocket)
	if err != nil {
		return nil, err
	}
	_ = conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
	if _, err = conn.Write(dst.Addr().AsSlice()); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetWriteDeadline(time.Time{})
	return conn, nil
}

// ManagedChannel resolves only an active, matched business site. Static
// channels and their credential files continue to work independently.
func ManagedChannel(site Site, channel string) (ChannelPeer, bool) {
	manager := configuredGateways.Load()
	if manager == nil {
		return ChannelPeer{}, false
	}
	return manager.channel(site, channel)
}

// StartAutomaticGateways is called after the machine-only mTLS listener has
// started. Only the local HTTPS terminator reaches the gateway HTTP listener.
func StartAutomaticGateways() (func(), error) {
	m := configuredGateways.Load()
	if m == nil {
		return func() {}, nil
	}
	listener, err := net.Listen("tcp", m.service.automation.settings.GatewayListen)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopBridge := func() {}
	if socket := m.service.automation.settings.VPNSocket; socket != "" {
		stopBridge, err = sitebridge.StartHost(ctx, sitebridge.Host{Dir: filepath.Dir(socket), Control: strings.TrimPrefix(m.service.automation.settings.GatewayControlOrigin, "https://"), Issuer: m.service.Issuer, HTTPProxy: os.Getenv("GVA_IDENTITY_HTTP_PROXY")})
		if err != nil {
			cancel()
			_ = listener.Close()
			return nil, err
		}
	}
	server := &http.Server{Handler: m, ReadHeaderTimeout: 6 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 64 << 10}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer m.close()
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for ctx.Err() == nil {
			if err := m.refresh(ctx); err != nil && ctx.Err() == nil {
				zap.L().Warn("managed site gateway refresh incomplete")
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			cancel()
			zap.L().Error("managed gateway listener stopped", zap.Error(err))
		}
	}()
	return func() {
		cancel()
		stopBridge()
		_ = server.Close()
		<-done
		configuredGateways.CompareAndSwap(m, nil)
	}, nil
}
