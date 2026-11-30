package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"go.uber.org/zap"
)

const siteControlTLSBind = "GVA_SITE_CONTROL_TLS_BIND"

// The additional listener exposes only site-control machine routes. The
// identity comes from Go's verified TLS chains, not forwarded HTTP headers.
func startSiteControlTLS(handler http.Handler, routerPrefix string) (func(), error) {
	address := strings.TrimSpace(os.Getenv(siteControlTLSBind))
	if address == "" {
		return func() {}, nil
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
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	server := &http.Server{
		Handler:           siteControlMachineRoutes(handler, routerPrefix),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    32 << 10,
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS12, ClientAuth: tls.RequireAndVerifyClientCert,
			ClientCAs: clientCAs, Certificates: []tls.Certificate{cert},
		},
	}
	go func() {
		if err := server.ServeTLS(listener, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			zap.L().Error("站点授权 mTLS listener 停止", zap.Error(err))
		}
	}()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}, nil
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
			"POST /site-control/agent/ack", "POST /site-control/agent/events",
			"POST /site-control/gateway/consume", "POST /site-control/gateway/check", "POST /site-control/gateway/health":
		default:
			http.NotFound(w, r)
			return
		}
		copy := r.Clone(r.Context())
		copy.URL.Path = routerPrefix + path
		next.ServeHTTP(w, copy)
	})
}
