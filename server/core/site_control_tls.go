package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	"go.uber.org/zap"
)

const (
	siteControlTLSBind   = "GVA_SITE_CONTROL_TLS_BIND"
	siteAlertVPNBind     = "GVA_SITE_ALERT_VPN_BIND"
	siteControlEventPath = "/api/site-control/agent/events"
	siteAlertIngestPath  = "/api/site-control/alerts/ingest"
)

// The additional listener exposes only site-control machine routes. The
// identity comes from Go's verified TLS chains, not forwarded HTTP headers.
func startSiteControlTLS(handler http.Handler, routerPrefix string) (func(), error) {
	address := strings.TrimSpace(os.Getenv(siteControlTLSBind))
	alertAddress := strings.TrimSpace(os.Getenv(siteAlertVPNBind))
	if address == "" && alertAddress == "" {
		return func() {}, nil
	}
	if alertAddress != "" {
		bind, err := netip.ParseAddrPort(alertAddress)
		if err != nil || !bind.Addr().Is4() || !bind.Addr().IsPrivate() || bind.Port() == 0 {
			return nil, errors.New("告警 mTLS 入口须绑定 OpenVPN 服务端的私有 IPv4 地址和端口")
		}
	}
	cert, err := tls.LoadX509KeyPair(os.Getenv("GVA_SITE_CONTROL_TLS_CERT_FILE"), os.Getenv("GVA_SITE_CONTROL_TLS_KEY_FILE"))
	if err != nil {
		return nil, err
	}
	pem, err := os.ReadFile(os.Getenv("GVA_SITE_CONTROL_TLS_CLIENT_CA_FILE"))
	if err != nil {
		return nil, err
	}
	clientCAs := x509.NewCertPool()
	if !clientCAs.AppendCertsFromPEM(pem) {
		return nil, errors.New("站点授权 mTLS 的客户端 CA 文件无效")
	}
	machine := siteControlMachineRoutes(handler, routerPrefix)
	var servers []*http.Server
	for _, entry := range []struct {
		address    string
		handler    http.Handler
		clientAuth tls.ClientAuthType
	}{
		{address, machine, tls.RequireAndVerifyClientCert},
		{alertAddress, siteControlAlertRoutes(handler, routerPrefix), tls.VerifyClientCertIfGiven},
	} {
		if entry.address == "" {
			continue
		}
		listener, err := net.Listen("tcp", entry.address)
		if err != nil {
			for _, server := range servers {
				_ = server.Close()
			}
			return nil, err
		}
		servers = append(servers, serveSiteControlTLS(listener, entry.handler, cert, clientCAs, entry.clientAuth))
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, server := range servers {
			_ = server.Shutdown(ctx)
		}
	}, nil
}

func serveSiteControlTLS(listener net.Listener, handler http.Handler, cert tls.Certificate, clientCAs *x509.CertPool, clientAuth tls.ClientAuthType) *http.Server {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    32 << 10,
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS12, ClientAuth: clientAuth,
			ClientCAs: clientCAs, Certificates: []tls.Certificate{cert},
		},
	}
	go func() {
		defer listener.Close()
		if err := server.ServeTLS(listener, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			zap.L().Error("站点授权 mTLS listener 停止", zap.Error(err))
		}
	}()
	return server
}

func siteControlAlertRoutes(next http.Handler, routerPrefix string) http.Handler {
	machine := siteControlMachineRoutes(next, routerPrefix)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.Method != http.MethodPost || r.URL.RawPath != "" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case siteControlEventPath:
			machine.ServeHTTP(w, r)
		case siteAlertIngestPath:
			forwardSiteControlRoute(next, routerPrefix, w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func siteControlMachineRoutes(next http.Handler, routerPrefix string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || r.URL.RawPath != "" || !strings.HasPrefix(r.URL.Path, "/api/site-control/") {
			http.NotFound(w, r)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/api")
		switch r.Method + " " + path {
		case "GET /site-control/agent/snapshot",
			"POST /site-control/agent/ack", "POST /site-control/agent/events", "POST /site-control/alerts/ingest",
			"POST /site-control/gateway/consume", "POST /site-control/gateway/check", "POST /site-control/gateway/health":
		default:
			http.NotFound(w, r)
			return
		}
		forwardSiteControlRoute(next, routerPrefix, w, r)
	})
}

func forwardSiteControlRoute(next http.Handler, routerPrefix string, w http.ResponseWriter, r *http.Request) {
	copy := r.Clone(r.Context())
	copy.URL.Path = routerPrefix + strings.TrimPrefix(r.URL.Path, "/api")
	next.ServeHTTP(w, copy)
}
