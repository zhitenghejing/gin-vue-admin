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

	"github.com/flipped-aurora/gin-vue-admin/server/internal/sitebridge"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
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
	if alertAddress != "" && !strings.HasPrefix(alertAddress, "unix:") {
		bind, err := netip.ParseAddrPort(alertAddress)
		if err != nil || !bind.Addr().Is4() || !bind.Addr().IsPrivate() || bind.Port() == 0 {
			return nil, errors.New("VPN 报警入口须绑定 OpenVPN 服务端的私有 IPv4 地址和端口")
		}
	}
	origin, err := sitecontrol.AlertVPNOrigin(alertAddress)
	if err != nil {
		return nil, err
	}
	plainAlerts := strings.HasPrefix(origin, "http://")
	var machineTLS, alertTLS *tls.Config
	if address != "" || !plainAlerts {
		machineTLS, err = siteControlTLSConfig()
		if err != nil {
			return nil, err
		}
		if !plainAlerts {
			alertTLS = machineTLS.Clone()
			alertTLS.ClientAuth = tls.VerifyClientCertIfGiven
		}
	}
	var servers []*http.Server
	for _, entry := range []struct {
		address string
		handler http.Handler
		config  *tls.Config
	}{
		{address, siteControlMachineRoutes(handler, routerPrefix), machineTLS},
		{alertAddress, siteControlAlertRoutes(handler, routerPrefix), alertTLS},
	} {
		if entry.address == "" {
			continue
		}
		var listener net.Listener
		if socket, ok := strings.CutPrefix(entry.address, "unix:"); ok && entry.address == alertAddress {
			listener, err = sitebridge.ListenAlerts(socket)
		} else {
			listener, err = net.Listen("tcp", entry.address)
		}
		if err != nil {
			for _, server := range servers {
				_ = server.Close()
			}
			return nil, err
		}
		servers = append(servers, serveSiteControl(listener, entry.handler, entry.config))
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, server := range servers {
			_ = server.Shutdown(ctx)
		}
	}, nil
}

func siteControlTLSConfig() (*tls.Config, error) {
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
	return &tls.Config{
		MinVersion: tls.VersionTLS12, ClientAuth: tls.RequireAndVerifyClientCert,
		ClientCAs: clientCAs, Certificates: []tls.Certificate{cert},
	}, nil
}

func serveSiteControl(listener net.Listener, handler http.Handler, cfg *tls.Config) *http.Server {
	server := &http.Server{
		Handler: handler, TLSConfig: cfg,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	go func() {
		defer listener.Close()
		var err error
		if cfg == nil {
			err = server.Serve(listener)
		} else {
			err = server.ServeTLS(listener, "", "")
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			zap.L().Error("站点专用监听停止", zap.Error(err))
		}
	}()
	return server
}

func siteControlAlertRoutes(next http.Handler, routerPrefix string) http.Handler {
	machine := siteControlMachineRoutes(next, routerPrefix)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.RawPath != "" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Path {
		case siteControlEventPath:
			machine.ServeHTTP(w, r)
		case siteAlertIngestPath:
			forwardSiteControlRoute(next, routerPrefix, w, sitecontrol.WithAlertListener(r, true))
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
		if r.URL.Path == siteAlertIngestPath {
			r = sitecontrol.WithAlertListener(r, false)
		}
		forwardSiteControlRoute(next, routerPrefix, w, r)
	})
}

func forwardSiteControlRoute(next http.Handler, routerPrefix string, w http.ResponseWriter, r *http.Request) {
	copy := r.Clone(r.Context())
	copy.URL.Path = routerPrefix + strings.TrimPrefix(r.URL.Path, "/api")
	next.ServeHTTP(w, copy)
}
