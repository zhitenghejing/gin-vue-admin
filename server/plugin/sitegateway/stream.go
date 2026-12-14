package sitegateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httputil"
	"time"
)

const accessPollInterval = 5 * time.Second

// A successful handshake does not grant indefinite access. Revalidate the
// original grant while the response is open and cancel the upstream on loss.
func (g *Gateway) watchAccess(parent context.Context, s session) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(parent, s.authUntil.Sub(g.clock()))
	go func() {
		ticker := time.NewTicker(accessPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				check, finish := context.WithTimeout(ctx, 4*time.Second)
				control, _ := g.peers()
				err := control.call(check, "/api/site-control/gateway/check", s, http.StatusNoContent, nil)
				finish()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel
}

func (g *Gateway) forwardTerminal(w http.ResponseWriter, browser, upstream *http.Request, night peerClient) {
	for _, key := range []string{"Sec-WebSocket-Key", "Sec-WebSocket-Version", "Sec-WebSocket-Protocol"} {
		for _, value := range browser.Header.Values(key) {
			upstream.Header.Add(key, value)
		}
	}
	upstream.Header.Set("Connection", "Upgrade")
	upstream.Header.Set("Upgrade", "websocket")
	ctx, cancel := context.WithCancel(upstream.Context())
	defer cancel()
	headers := time.AfterFunc(headerTimeout(night), cancel)
	defer headers.Stop()
	proxy := httputil.ReverseProxy{
		Transport: night.http.Transport,
		// The caller built and signed the upstream URL, and filtered inbound
		// headers. Do not introduce browser-controlled forwarding headers.
		Rewrite: func(request *httputil.ProxyRequest) {
			request.Out.URL.RawQuery = upstream.URL.RawQuery
		},
		ModifyResponse: func(response *http.Response) error {
			headers.Stop()
			for name := range response.Header {
				switch name {
				case "Connection", "Upgrade", "Sec-Websocket-Accept", "Sec-Websocket-Protocol", "Content-Type":
				default:
					response.Header.Del(name)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "设备控制台暂不可用", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, upstream.WithContext(ctx))
}

func headerTimeout(night peerClient) time.Duration {
	if night.http.Timeout > 0 {
		return night.http.Timeout
	}
	return 12 * time.Second
}

func copyEventStream(w http.ResponseWriter, body io.Reader) {
	controller := http.NewResponseController(w)
	if err := controller.Flush(); err != nil {
		return
	}
	var buffer [16 * 1024]byte
	for {
		n, err := body.Read(buffer[:])
		if n > 0 {
			if _, err := w.Write(buffer[:n]); err != nil {
				return
			}
			if err := controller.Flush(); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
