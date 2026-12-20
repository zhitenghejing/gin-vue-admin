package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
)

func TestSiteControlMachineRoutes(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tenant-api/site-control/agent/snapshot" {
			t.Errorf("unexpected native route %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	for _, tc := range []struct {
		name, method, path string
		verified           bool
		want               int
	}{
		{"snapshot", "GET", "/api/site-control/agent/snapshot", true, 204},
		{"spoofed identity header", "GET", "/api/site-control/agent/snapshot", false, 404},
		{"wrong method", "POST", "/api/site-control/agent/snapshot", true, 404},
		{"admin API", "GET", "/api/site-control/overview", true, 404},
		{"encoded path", "GET", "/api/site-control/agent/%73napshot", true, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("X-Client-Cert", "untrusted")
			if tc.verified {
				req.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}
			}
			res := httptest.NewRecorder()
			siteControlMachineRoutes(next, "/tenant-api").ServeHTTP(res, req)
			if res.Code != tc.want {
				t.Fatalf("got status %d, want %d", res.Code, tc.want)
			}
		})
	}
}

func TestSiteControlAlertRoutes(t *testing.T) {
	handler := siteControlAlertRoutes(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tenant-api/site-control/agent/events" && r.URL.Path != "/tenant-api/site-control/alerts/ingest" {
			t.Errorf("unexpected native route %s", r.URL.Path)
		}
		if r.URL.Path == "/tenant-api/site-control/alerts/ingest" && sitecontrol.AlertIngress(r.Context()) != "vpn" {
			t.Error("VPN listener did not mark the alert")
		}
		w.WriteHeader(http.StatusAccepted)
	}), "/tenant-api")
	for _, tc := range []struct {
		method, path string
		verified     bool
		want         int
	}{
		{"POST", siteControlEventPath, true, http.StatusAccepted},
		{"POST", siteAlertIngestPath, true, http.StatusAccepted},
		{"POST", siteAlertIngestPath, false, http.StatusAccepted},
		{"GET", "/api/site-control/alerts", true, http.StatusNotFound},
		{"POST", siteControlEventPath, false, http.StatusNotFound},
		{"GET", siteControlEventPath, true, http.StatusNotFound},
		{"GET", "/api/site-control/agent/snapshot", true, http.StatusNotFound},
		{"POST", "/api/site-control/agent/ack", true, http.StatusNotFound},
		{"POST", "/api/site-control/agent/%65vents", true, http.StatusNotFound},
	} {
		req := httptest.NewRequest(tc.method, "https://hub.invalid"+tc.path, nil)
		if tc.verified {
			req.TLS = &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != tc.want {
			t.Errorf("%s %s (verified=%t): got status %d, want %d", tc.method, tc.path, tc.verified, res.Code, tc.want)
		}
	}
}

func TestVPNHTTPAlertListener(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "alerts.sock")
	t.Setenv(siteControlTLSBind, "")
	t.Setenv("GVA_SITE_CONTROL_TLS_CERT_FILE", "")
	t.Setenv(siteAlertVPNBind, "unix:"+socket)
	t.Setenv("GVA_SITE_ALERT_VPN_ORIGIN", "http://10.10.12.1:9444")
	stop, err := startSiteControlTLS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil || r.URL.Path != "/tenant-api/site-control/alerts/ingest" || sitecontrol.AlertIngress(r.Context()) != "vpn" {
			t.Error("unexpected HTTP request on VPN listener")
		}
		w.WriteHeader(http.StatusNoContent)
	}), "/tenant-api")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	client := http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
	defer client.CloseIdleConnections()
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"POST", siteAlertIngestPath, 204},
		{"GET", siteAlertIngestPath, 404},
		{"POST", siteControlEventPath, 404},
		{"POST", "/api/site-control/alerts/token", 404},
		{"GET", "/api/site-control/overview", 404},
		{"POST", "/api/site-control/alerts/%69ngest", 404},
	} {
		req, err := http.NewRequest(tc.method, "http://10.10.12.1:9444"+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Client-Cert", "untrusted")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != tc.want {
			t.Errorf("%s %s: got %d want %d", tc.method, tc.path, res.StatusCode, tc.want)
		}
	}
}

func TestVPNHTTPOrigin(t *testing.T) {
	const bind = "10.10.12.1:9444"
	for _, origin := range []string{"http://example.com:9444", "http://127.0.0.1:9444", "http://8.8.8.8:9444", "http://10.10.12.1:0", "http://10.10.12.1:9444/path", "http://10.10.12.1:9444?foo=1", "http://user@10.10.12.1:9444"} {
		t.Setenv("GVA_SITE_ALERT_VPN_ORIGIN", origin)
		if _, err := sitecontrol.AlertVPNOrigin("unix:/private/alerts.sock"); err == nil {
			t.Errorf("accepted %q", origin)
		}
	}
	t.Setenv("GVA_SITE_ALERT_VPN_ORIGIN", "http://"+bind)
	if _, err := sitecontrol.AlertVPNOrigin("10.10.12.2:9444"); err == nil {
		t.Error("accepted mismatched direct binding")
	}
	if origin, err := sitecontrol.AlertVPNOrigin(bind); err != nil || origin != "http://"+bind {
		t.Errorf("failed HTTP configuration %s %v", origin, err)
	}
}
