package core

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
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
