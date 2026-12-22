package sitegateway

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/oauth2"
)

func mustURL(t *testing.T, value string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func testGateway(t *testing.T, now time.Time) *Gateway {
	t.Helper()
	return &Gateway{
		origin: mustURL(t, "https://site.example"), siteID: "site-a",
		issuer: mustURL(t, "https://identity.example/realms/ops"), requiredACR: "mfa",
		maxAge: 10 * time.Minute, signingKey: []byte(strings.Repeat("s", 32)),
		clock: func() time.Time { return now }, flows: map[string]loginFlow{}, sessions: map[string]session{},
	}
}

func browserRequest(method, path string, body io.Reader) *http.Request {
	request := httptest.NewRequest(method, path, body)
	request.Host = "site.example"
	return request
}

func TestOIDCLaunchChecksBrowserAndRecentMFA(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	g := testGateway(t, now)
	var issuer, nonce, expectedChallenge, requestedSubject string
	var exchanges, consumes int
	var authTime time.Time
	idp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/realms/ops/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer": issuer, "authorization_endpoint": issuer + "/protocol/openid-connect/auth",
				"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys",
				"id_token_signing_alg_values_supported": []string{"RS256"},
			})
		case "/realms/ops/keys":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
				"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "pilot",
				"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
			}}})
		case "/realms/ops/token":
			exchanges++
			if r.ParseForm() != nil || oauth2.S256ChallengeFromVerifier(r.Form.Get("code_verifier")) != expectedChallenge || r.Form.Get("redirect_uri") != g.origin.String()+"/access/callback" {
				t.Error("unexpected token request verifier or redirect URI")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
				"iss": issuer, "sub": requestedSubject, "aud": "remote-web", "azp": "remote-web",
				"nonce": nonce, "acr": "mfa", "auth_time": authTime.Unix(),
				"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
			})
			token.Header["kid"] = "pilot"
			raw, err := token.SignedString(key)
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "unused", "token_type": "Bearer", "id_token": raw})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(idp.Close)
	issuer = idp.URL + "/realms/ops"
	g.issuer, g.oidcClient = mustURL(t, issuer), idp.Client()
	provider, err := oidc.NewProvider(oidc.ClientContext(context.Background(), g.oidcClient), issuer)
	if err != nil {
		t.Fatal(err)
	}
	g.oauth = oauth2.Config{ClientID: "remote-web", ClientSecret: "test-only", Endpoint: provider.Endpoint(),
		RedirectURL: g.origin.String() + "/access/callback", Scopes: []string{oidc.ScopeOpenID}}
	g.verify = provider.Verifier(&oidc.Config{ClientID: "remote-web"}).Verify
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		consumes++
		var request map[string]string
		if r.Method != http.MethodPost || r.URL.Path != "/api/site-control/gateway/consume" || json.NewDecoder(r.Body).Decode(&request) != nil {
			t.Error("invalid consume request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if request["siteId"] != "site-a" || request["issuer"] != issuer || request["launch"] != "control-launch-value-123" || request["subject"] != "employee-a" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(grant{SiteID: "site-a", TenantID: "tenant-a", PersonID: "employee-a", GrantID: "grant-a",
			GrantVersion: 3, ExpiresAt: now.Add(time.Hour), RequestID: "launch-a"})
	}))
	t.Cleanup(control.Close)
	g.control = peerClient{mustURL(t, control.URL), control.Client()}
	for _, tc := range []struct {
		name, subject  string
		authAt         time.Time
		want, calls    int
		sessionCreated bool
	}{
		{"expired MFA", "employee-a", now.Add(-11 * time.Minute), http.StatusUnauthorized, 0, false},
		{"different employee", "employee-b", now.Add(-time.Minute), http.StatusForbidden, 1, false},
		{"matched employee", "employee-a", now.Add(-time.Minute), http.StatusSeeOther, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requestedSubject, authTime = tc.subject, tc.authAt
			start := httptest.NewRecorder()
			g.ServeHTTP(start, browserRequest(http.MethodGet, "/access/start?launch=control-launch-value-123", nil))
			location := mustURL(t, start.Header().Get("Location"))
			params := location.Query()
			if start.Code != http.StatusSeeOther || len(start.Result().Cookies()) != 1 || params.Get("code_challenge_method") != "S256" || params.Get("max_age") != "600" || params.Get("acr_values") != "mfa" || params.Get("prompt") != "none" || params.Get("launch") != "" {
				t.Fatal("missing bounded confidential authorization flow")
			}
			nonce, expectedChallenge = params.Get("nonce"), params.Get("code_challenge")
			browserCookie := start.Result().Cookies()[0]
			if !browserCookie.Secure || !browserCookie.HttpOnly || browserCookie.Name != flowCookie || browserCookie.Path != "/" {
				t.Fatal("unsafe browser proof cookie")
			}
			callbackURL := "/access/callback?code=code&state=" + params.Get("state")
			before := exchanges
			wrongBrowser := browserRequest(http.MethodGet, callbackURL, nil)
			wrongBrowser.AddCookie(&http.Cookie{Name: flowCookie, Value: "wrong-browser"})
			wrong := httptest.NewRecorder()
			g.ServeHTTP(wrong, wrongBrowser)
			if wrong.Code != http.StatusUnauthorized || exchanges != before {
				t.Fatal("callback proceeded without the browser proof")
			}
			callback := browserRequest(http.MethodGet, callbackURL, nil)
			callback.AddCookie(browserCookie)
			out := httptest.NewRecorder()
			g.ServeHTTP(out, callback)
			var hasSession bool
			for _, cookie := range out.Result().Cookies() {
				hasSession = hasSession || cookie.Name == sessionCookie && cookie.Value != ""
			}
			if out.Code != tc.want || consumes != tc.calls || hasSession != tc.sessionCreated {
				t.Fatalf("response %d, consumed %d, session=%v", out.Code, consumes, hasSession)
			}
			if hasSession && out.Header().Get("Location") != "/site/v17/login" {
				t.Fatal("Night login redirect missing")
			}
			replay := httptest.NewRecorder()
			g.ServeHTTP(replay, callback)
			if replay.Code != http.StatusUnauthorized || exchanges != before+1 {
				t.Fatal("used OIDC transaction was replayable")
			}
		})
	}
}

func TestSilentLaunchRequiresSignInAtGVA(t *testing.T) {
	g := testGateway(t, time.Now())
	g.oauth.Endpoint.AuthURL = "https://identity.example/realms/ops/protocol/openid-connect/auth"
	start := httptest.NewRecorder()
	g.ServeHTTP(start, browserRequest(http.MethodGet, "/access/start?launch=control-launch-value-123", nil))
	state := mustURL(t, start.Header().Get("Location")).Query().Get("state")
	cookie := start.Result().Cookies()[0]

	callback := "/access/callback?state=" + state + "&error=login_required"
	handle := func(path string, proof *http.Cookie) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := browserRequest(http.MethodGet, path, nil)
		r.AddCookie(proof)
		g.ServeHTTP(w, r)
		return w
	}
	if out := handle(callback, &http.Cookie{Name: flowCookie, Value: "other-browser"}); strings.Contains(out.Body.String(), "回中控重新登录") {
		t.Fatal("another browser accepted the transaction")
	}
	if out := handle(callback+"&code=unexpected", cookie); strings.Contains(out.Body.String(), "回中控重新登录") {
		t.Fatal("accepted ambiguous response containing both an error and a code")
	}
	out := handle(callback, cookie)
	cookies := out.Result().Cookies()
	if out.Code != http.StatusUnauthorized || !strings.Contains(out.Body.String(), "回中控重新登录") ||
		len(cookies) != 1 || cookies[0].Name != flowCookie || cookies[0].MaxAge != -1 {
		t.Fatal("no single-use recovery response for unavailable SSO")
	}
	if repeat := handle(callback, cookie); strings.Contains(repeat.Body.String(), "回中控重新登录") {
		t.Fatal("replayed the error callback")
	}
}

func TestRemoteRequestsAreScopedAndSigned(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	g := testGateway(t, now)
	var controlCode, calls, checks int
	controlCode = http.StatusNoContent
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checks++
		var requested session
		if r.Method != http.MethodPost || r.URL.Path != "/api/site-control/gateway/check" || json.NewDecoder(r.Body).Decode(&requested) != nil {
			t.Error("invalid grant check")
		}
		if requested.SiteID != "site-a" || requested.Subject != "subject" || requested.GrantVersion != 3 {
			t.Error("wrong authenticated site grant")
		}
		w.WriteHeader(controlCode)
	}))
	t.Cleanup(control.Close)
	g.control = peerClient{mustURL(t, control.URL), control.Client()}
	var redirect string
	night := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Forwarded-Host") != "" || strings.Contains(r.Header.Get("Cookie"), sessionCookie) {
			t.Error("the proxy forwarded a browser identity header or gateway cookie")
		}
		if !allowedRoute(r.Method, r.URL.Path) || !strings.Contains(r.Header.Get("Cookie"), "__Host-v17_night=local-cookie") {
			t.Error("unexpected site route or local cookie")
		}
		actor := r.Header.Get("X-V17-Actor")
		claims, err := base64.RawURLEncoding.DecodeString(actor)
		if err != nil || !strings.Contains(string(claims), `"channel":"web"`) || !strings.Contains(string(claims), `"requestId":"req-a"`) || !strings.Contains(string(claims), `"subject":"subject"`) {
			t.Error("invalid authenticated actor")
		}
		checksum := sha256.Sum256(body)
		sigInput := strings.Join([]string{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, hex.EncodeToString(checksum[:]), actor, r.Header.Get("X-V17-Time"), r.Header.Get("X-V17-Nonce")}, "\n")
		mac := hmac.New(sha256.New, g.signingKey)
		_, _ = mac.Write([]byte(sigInput))
		if r.Header.Get("X-V17-Signature") != base64.RawURLEncoding.EncodeToString(mac.Sum(nil)) {
			t.Error("site request failed integrity contract")
		}
		if redirect != "" {
			w.Header().Set("Location", redirect)
			w.WriteHeader(http.StatusSeeOther)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "fake", Path: "/", HttpOnly: true, Secure: true})
		http.SetCookie(w, &http.Cookie{Name: "__Host-v17_night", Value: "rotated", Path: "/", HttpOnly: true, Secure: true})
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(night.Close)
	client := night.Client()
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	g.night = peerClient{mustURL(t, night.URL), client}
	g.sessions[digest("gateway-cookie")] = session{
		grant: grant{SiteID: "site-a", TenantID: "tenant-a", PersonID: "person-a", GrantID: "grant-a",
			GrantVersion: 3, ExpiresAt: now.Add(time.Hour), RequestID: "req-a"},
		Issuer: g.issuer.String(), Subject: "subject", authUntil: now.Add(time.Minute),
	}
	request := func(method, path, origin, body string, withCookie bool) *httptest.ResponseRecorder {
		var input io.Reader
		if body != "" {
			input = strings.NewReader(body)
		}
		r := browserRequest(method, path, input)
		if withCookie {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "gateway-cookie"})
		}
		r.AddCookie(&http.Cookie{Name: "__Host-v17_night", Value: "local-cookie"})
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		r.Header.Set("X-V17-Actor", "forged")
		r.Header.Set("Authorization", "Bearer external-token")
		r.Header.Set("X-Forwarded-Host", "evil.invalid")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w
	}
	for _, blocked := range []string{"/v1/n9e/targets", "/api/n9e/admin", "/site/v17/api/targets/1/../alerts", "/site/v17/api/targets/%31", "/site/v17/api/targets/1%2fnote", "/site/v17/ui/index.html", "/site/v17/ui/assets/site-access-abcd1234.js.map", "/site/v17/ui/assets/%2e%2e/x-abcd1234.js"} {
		if res := request(http.MethodGet, blocked, "", "", true); res.Code != http.StatusNotFound {
			t.Errorf("route %s: %d", blocked, res.Code)
		}
	}
	wrongSite := httptest.NewRecorder()
	wrongHost := browserRequest(http.MethodGet, "/site/v17/", nil)
	wrongHost.Host = "other.example"
	g.ServeHTTP(wrongSite, wrongHost)
	if wrongSite.Code != http.StatusNotFound {
		t.Error("gateway did not pin browser host")
	}
	for _, protected := range []string{"/api/n9e/alert-cur-events/list", "/api/n9e/self/profile", "/assets/index-abcd1234.js"} {
		if res := request(http.MethodGet, protected, "", "", false); res.Code != http.StatusUnauthorized {
			t.Fatalf("admitted %s without independent session: %d", protected, res.Code)
		}
	}
	if res := request(http.MethodPut, "/api/n9e/targets/note", "https://other.example", `{"note":"test"}`, true); res.Code != http.StatusForbidden {
		t.Fatal("cross-origin write allowed")
	}
	if checks != 0 || calls != 0 {
		t.Fatal("blocked requests reached backends")
	}
	out := request(http.MethodGet, "/api/n9e/alert-cur-events/list?limit=10", "", "", true)
	if out.Code != http.StatusOK || checks != 1 || calls != 1 || out.Header().Get("X-Request-ID") != "req-a" {
		t.Fatalf("scoped request did not reach site, code %d", out.Code)
	}
	if cookies := out.Result().Cookies(); len(cookies) != 1 || cookies[0].Name != "__Host-v17_night" {
		t.Fatal("response cookie allowlist not enforced")
	}
	out = request(http.MethodPut, "/api/n9e/targets/note", "https://site.example", `{"note":"test"}`, true)
	if out.Code != http.StatusOK || checks != 2 || calls != 2 {
		t.Fatal("approved write failed")
	}
	redirect = "https://outside.example/site/v17/"
	if out := request(http.MethodGet, "/site/v17/login", "", "", true); out.Code != http.StatusBadGateway {
		t.Fatal("arbitrary upstream redirect relayed")
	}
	redirect = g.issuer.String() + "/protocol/openid-connect/auth?state=ready"
	if out := request(http.MethodGet, "/site/v17/login", "", "", true); out.Code != http.StatusSeeOther || out.Header().Get("Location") != redirect {
		t.Fatal("configured Keycloak authorization redirect not relayed")
	}
	controlCode = http.StatusServiceUnavailable
	if out := request(http.MethodGet, "/api/n9e/alert-cur-events/list", "", "", true); out.Code != http.StatusServiceUnavailable || calls != 4 {
		t.Fatal("authorization outage did not fail closed")
	}
	controlCode = http.StatusForbidden
	if out := request(http.MethodGet, "/api/n9e/alert-cur-events/list", "", "", true); out.Code != http.StatusForbidden || calls != 4 || len(out.Result().Cookies()) != 1 || out.Result().Cookies()[0].MaxAge != -1 {
		t.Fatal("grant revocation did not clear gateway session")
	}
}

func TestReachabilityIsReportedFromPrivateRoute(t *testing.T) {
	g := testGateway(t, time.Now())
	var reachable = true
	night := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/site/v17/health" {
			t.Error("incorrect private health probe")
		}
		if reachable {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(night.Close)
	g.night = peerClient{mustURL(t, night.URL), night.Client()}
	var reported []bool
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Healthy bool `json:"healthy"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/api/site-control/gateway/health" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("incorrect gateway health report")
		}
		reported = append(reported, body.Healthy)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(control.Close)
	g.control = peerClient{mustURL(t, control.URL), control.Client()}
	g.reportHealthOnce(context.Background())
	reachable = false
	g.reportHealthOnce(context.Background())
	if len(reported) != 2 || !reported[0] || reported[1] {
		t.Fatalf("unexpected site readiness reports: %v", reported)
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, browserRequest(http.MethodGet, "/site/v17/health", nil))
	if w.Code != http.StatusNotFound {
		t.Fatal("private health endpoint was exposed to a browser")
	}
}

func TestHTTP2BodylessOperations(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := readRequestBody(w, r, false); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	for _, tc := range []struct {
		method string
		body   io.Reader
		status int
	}{
		{http.MethodGet, nil, http.StatusNoContent},
		{http.MethodPost, nil, http.StatusNoContent},
		{http.MethodGet, strings.NewReader("unexpected"), http.StatusBadRequest},
	} {
		req, err := http.NewRequest(tc.method, server.URL, tc.body)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.ProtoMajor != 2 || resp.StatusCode != tc.status {
			t.Fatalf("%s returned %s %d, want HTTP/2 %d", tc.method, resp.Proto, resp.StatusCode, tc.status)
		}
	}
}

func TestEmployeeOverviewReadOnlyRoutes(t *testing.T) {
	for _, path := range []string{"landing/alerts", "landing/alert-transitions", "targets/device-metrics", "agents/categraf/meta", "collection/features"} {
		route := "/api/n9e/" + path
		if !allowedRoute("GET", route) {
			t.Errorf("missing read %s", route)
		}
		for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
			if allowedRoute(method, route) {
				t.Errorf("unexpected %s %s", method, route)
			}
		}
		for _, suffix := range []string{"/", "/edit", "-extra"} {
			if allowedRoute("GET", route+suffix) {
				t.Errorf("unexpected alias %s%s", route, suffix)
			}
		}
	}
}
