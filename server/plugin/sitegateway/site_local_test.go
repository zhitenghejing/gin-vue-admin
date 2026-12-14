package sitegateway

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newSiteLocalSession(g *Gateway) session {
	now := g.clock()
	return session{
		grant: grant{SiteID: g.siteID, TenantID: "tenant-a", PersonID: "person-a", GrantID: "grant-a",
			GrantVersion: 1, WebScope: siteLocalScope, ExpiresAt: now.Add(time.Hour), RequestID: "req-a"},
		Issuer: g.issuer.String(), Subject: "subject", authUntil: now.Add(time.Minute),
	}
}

func TestSiteLocalGatewayUsesGrantModeAndKeepsAdministrativeRoutesPrivate(t *testing.T) {
	g := testGateway(t, time.Now())
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var checked grant
		if json.NewDecoder(r.Body).Decode(&checked) != nil || checked.WebScope != siteLocalScope {
			t.Error("control check was not bound to the site-local mode")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer control.Close()
	g.control = peerClient{mustURL(t, control.URL), control.Client()}
	var observed atomic.Int32
	night := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observed.Add(1)
		if r.Header.Get("X-V17-Signature") == "" || r.Header.Get("Authorization") != "" || r.URL.Path != "/api/n9e/archives/1/files" {
			t.Error("site received an unsigned or unexpected request")
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusCreated)
	}))
	defer night.Close()
	g.night = peerClient{mustURL(t, night.URL), night.Client()}
	local := newSiteLocalSession(g)
	g.sessions[digest("local-cookie")] = local
	legacy := local
	legacy.WebScope = ""
	g.sessions[digest("legacy-cookie")] = legacy

	send := func(path, cookie string) int {
		body := "--boundary\r\nContent-Disposition: form-data; name=\"file\"; filename=\"test.txt\"\r\n\r\ntext\r\n--boundary--\r\n"
		req := browserRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Origin", g.origin.String())
		req.Header.Set("Content-Type", "multipart/form-data; boundary=boundary")
		req.Header.Set("Authorization", "browser-authorization")
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
		res := httptest.NewRecorder()
		g.ServeHTTP(res, req)
		return res.Code
	}
	if status := send("/api/n9e/archives/1/files", "local-cookie"); status != http.StatusCreated {
		t.Fatalf("site-local signed upload returned %d", status)
	}
	for _, path := range []string{"/api/n9e/users", "/api/n9e/config", "/api/n9e/busi-group/7/members", "/v1/n9e/targets"} {
		if status := send(path, "local-cookie"); status != http.StatusNotFound {
			t.Errorf("blocked route %s returned %d", path, status)
		}
	}
	if status := send("/api/n9e/archives/1/files", "legacy-cookie"); status != http.StatusNotFound {
		t.Errorf("legacy authorization gained an expanded site route: %d", status)
	}
	if calls := observed.Load(); calls != 1 {
		t.Errorf("got %d upstream calls, expected only the signed upload", calls)
	}
}

func TestSiteLocalCatalogDraftBodyLimit(t *testing.T) {
	body := "{\"value\":\"" + strings.Repeat("a", maxWriteBody) + "\"}"
	for _, tc := range []struct {
		path  string
		local bool
		allow bool
	}{
		{"/api/n9e/collection/catalog/12/draft", true, true},
		{"/api/n9e/collection/catalog/12/publish", true, true},
		{"/api/n9e/collection/catalog/12/draft", false, false},
		{"/api/n9e/collection/catalog/12/metadata", true, false},
	} {
		req := browserRequest(http.MethodPut, tc.path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		loaded, err := readRequestBody(httptest.NewRecorder(), req, tc.local)
		if tc.allow && (err != nil || string(loaded) != body) {
			t.Errorf("%s: valid catalog draft rejected: %v", tc.path, err)
		}
		var limit *http.MaxBytesError
		if !tc.allow && !errors.As(err, &limit) {
			t.Errorf("%s: oversized request unexpectedly accepted: %v", tc.path, err)
		}
	}
}

func TestOnlyValidatedSiteLocalDashboardCanBeFramedSameOrigin(t *testing.T) {
	g := testGateway(t, time.Now())
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer control.Close()
	g.control = peerClient{mustURL(t, control.URL), control.Client()}
	night := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dashboard/8" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><title>Dashboard</title>")
	}))
	defer night.Close()
	g.night = peerClient{mustURL(t, night.URL), night.Client()}
	g.sessions[digest("local-cookie")] = newSiteLocalSession(g)
	for _, tc := range []struct{ path, cookie, header string }{
		{"/dashboard/7", "local-cookie", "SAMEORIGIN"},
		{"/dashboards/7", "local-cookie", "SAMEORIGIN"},
		{"/dashboard/8", "local-cookie", "DENY"},
		{"/dashboard/7", "", "DENY"},
		{"/dashboards", "local-cookie", "DENY"},
		{"/targets", "local-cookie", "DENY"},
	} {
		req := browserRequest(http.MethodGet, tc.path, nil)
		if tc.cookie != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: tc.cookie})
		}
		res := httptest.NewRecorder()
		g.ServeHTTP(res, req)
		if actual := res.Header().Get("X-Frame-Options"); actual != tc.header {
			t.Errorf("%s: expected %s, got %s", tc.path, tc.header, actual)
		}
	}
}

func TestSiteLocalTerminalClosesAfterGrantRevocation(t *testing.T) {
	g := testGateway(t, time.Now())
	var revoked atomic.Bool
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if revoked.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer control.Close()
	g.control = peerClient{mustURL(t, control.URL), control.Client()}
	night := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-V17-Signature") == "" || r.URL.Path != terminalSocket || r.URL.Query().Get("ticket") != "once" {
			t.Error("unsigned or unexpected terminal request")
		}
		conn, buffer, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_, _ = buffer.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n")
		if err := buffer.Flush(); err != nil {
			t.Error(err)
			return
		}
		_, _ = buffer.ReadByte()
	}))
	defer night.Close()
	g.night = peerClient{mustURL(t, night.URL), night.Client()}
	g.sessions[digest("local-cookie")] = newSiteLocalSession(g)
	gateway := httptest.NewServer(g)
	defer gateway.Close()

	conn, err := net.DialTimeout("tcp", gateway.Listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(accessPollInterval + 5*time.Second)); err != nil {
		t.Fatal(err)
	}
	_, err = io.WriteString(conn, "GET "+terminalSocket+"?ticket=once HTTP/1.1\r\nHost: site.example\r\nOrigin: https://site.example\r\nCookie: "+sessionCookie+"=local-cookie\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n")
	if err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil || response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("terminal handshake did not pass: %v %v", response, err)
	}
	revoked.Store(true)
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("terminal did not close on Web grant revocation: %v", err)
	}
}
