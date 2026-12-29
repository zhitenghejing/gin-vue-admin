package sitecontrol

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

// The real gateway and Nightingale each use their own authorization code,
// verifier, nonce and exact return address. Only the OIDC provider is local.
type loopbackLogin struct {
	key     *rsa.PrivateKey
	f       *autoFixture
	pending sync.Map
}

func newLoopbackLogin(t *testing.T, f *autoFixture) *loopbackLogin {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	return &loopbackLogin{key: key, f: f}
}

func (f *autoFixture) bindLoopbackIssuer(t *testing.T, issuer, caFile string) {
	t.Helper()
	// IdentityHTTPClient clones the default transport. Isolate the fixture
	// trust pool to this non-parallel test, including the directory lookup.
	prior := http.DefaultTransport
	local := prior.(*http.Transport).Clone()
	ca, err := os.ReadFile(caFile)
	require.NoError(t, err)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(ca))
	local.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	local.Proxy = nil
	http.DefaultTransport = local
	t.Cleanup(func() { http.DefaultTransport = prior; local.CloseIdleConnections() })
	global.GVA_CONFIG.Identity.Issuer = issuer
	s := &f.api.service
	s.Issuer = issuer
	require.NoError(t, s.DB.Model(&identity.IdentityAccount{}).Where("issuer = ?", testIssuer).Update("issuer", issuer).Error)
	require.NoError(t, s.DB.Model(&Person{}).Where("id = ?", f.engineer.ID).Update("issuer", issuer).Error)
	f.op.Issuer = issuer
	f.engineer.Issuer = issuer
	require.NoError(t, s.SaveCustomerAssignments(t.Context(), 1, CustomerAssignmentsInput{TenantID: f.tenant.ID, AdminUserIDs: []uint{f.op.ID}, ExpectedAdminUserIDs: []uint{}}))
}

func (p *loopbackLogin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	switch r.URL.Path {
	case "/realms/gva-local/clients-registrations/default":
		var client testRegistration
		if r.Header.Get("Authorization") != "Bearer directory-token" || json.NewDecoder(r.Body).Decode(&client) != nil {
			w.WriteHeader(403)
			return
		}
		p.f.clients.Store(client.ClientID, client)
		w.WriteHeader(http.StatusCreated)
		_ = enc.Encode(client)
	case "/realms/gva-local/protocol/openid-connect/token":
		if r.FormValue("grant_type") != "client_credentials" || r.FormValue("client_id") != "service" {
			w.WriteHeader(401)
			return
		}
		_ = enc.Encode(map[string]any{"access_token": "directory-token", "expires_in": 300})
	case "/admin/realms/gva-local/users/" + p.f.op.Subject:
		if r.Header.Get("Authorization") != "Bearer directory-token" {
			w.WriteHeader(401)
			return
		}
		_ = enc.Encode(map[string]any{"id": p.f.op.Subject, "enabled": true})
	case "/realms/gva-local/certs":
		_ = enc.Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "local", "n": base64.RawURLEncoding.EncodeToString(p.key.N.Bytes()), "e": "AQAB"}}})
	case "/realms/gva-local/userinfo":
		if r.Header.Get("Authorization") != "Bearer local-token" {
			w.WriteHeader(401)
			return
		}
		_ = enc.Encode(map[string]string{"sub": p.f.op.Subject, "preferred_username": "fixture", "email": "test@example.invalid"})
	case "/realms/gva-local/token":
		if r.Method != http.MethodPost || r.FormValue("grant_type") != "authorization_code" {
			w.WriteHeader(400)
			return
		}
		value, ok := p.pending.LoadAndDelete(r.FormValue("code"))
		if !ok {
			w.WriteHeader(400)
			return
		}
		q := value.(url.Values)
		client, secret, basic := r.BasicAuth()
		if !basic {
			client, secret = r.FormValue("client_id"), r.FormValue("client_secret")
		}
		registered, known := p.f.clients.Load(client)
		challenge := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if !known || registered.(testRegistration).Secret != secret || q.Get("client_id") != client || q.Get("redirect_uri") != r.FormValue("redirect_uri") || base64.RawURLEncoding.EncodeToString(challenge[:]) != q.Get("code_challenge") {
			w.WriteHeader(403)
			return
		}
		now := time.Now()
		acr := "mfa"
		if q.Get("acr_values") == "company-password" {
			acr = "company-password"
		}
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"iss": p.f.op.Issuer, "sub": p.f.op.Subject, "aud": client, "azp": client,
			"nonce": q.Get("nonce"), "acr": acr, "iat": now.Unix(), "auth_time": now.Unix(),
			"exp": now.Add(5 * time.Minute).Unix(), "preferred_username": "fixture",
		})
		token.Header["kid"] = "local"
		raw, err := token.SignedString(p.key)
		if err != nil {
			w.WriteHeader(500)
			return
		}
		_ = enc.Encode(map[string]any{"access_token": "local-token", "id_token": raw, "token_type": "Bearer", "expires_in": 300})
	default:
		http.NotFound(w, r)
	}
}

func (p *loopbackLogin) callback(t *testing.T, location, client string) string {
	t.Helper()
	u, err := url.Parse(location)
	require.NoError(t, err)
	q := u.Query()
	require.Equal(t, p.f.op.Issuer+"/protocol/openid-connect/auth", u.Scheme+"://"+u.Host+u.Path)
	require.Equal(t, client, q.Get("client_id"))
	require.Equal(t, "S256", q.Get("code_challenge_method"))
	for _, name := range []string{"state", "nonce", "code_challenge"} {
		require.NotEmpty(t, q.Get(name))
	}
	entry, ok := p.f.clients.Load(client)
	require.True(t, ok)
	require.Contains(t, entry.(testRegistration).RedirectURIs, q.Get("redirect_uri"))
	code, err := credentialSecret()
	require.NoError(t, err)
	p.pending.Store(code, q)
	callback, err := url.Parse(q.Get("redirect_uri"))
	require.NoError(t, err)
	return callback.Path + "?" + url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
}

func (p *loopbackLogin) exerciseLaunch(t *testing.T, f *autoFixture, site Site, gateway http.Handler) {
	t.Helper()
	s := f.api.service
	ctx := t.Context()
	_, err := s.StartLaunch(ctx, f.op, site.ID)
	require.ErrorIs(t, err, ErrDenied)
	grant, err := s.SaveGrant(ctx, 1, GrantInput{PersonID: f.engineer.ID, SiteID: site.ID, Channel: Web, StartsAt: time.Now().Add(-time.Minute), EndsAt: time.Now().Add(time.Hour)})
	require.NoError(t, err)
	savedAt := time.Now()
	var launch LaunchResult
	var lastState, lastReason string
	require.Eventually(t, func() bool {
		rows, readErr := s.MySites(ctx, f.op)
		if readErr != nil {
			return false
		}
		for _, row := range rows {
			if row.SiteID != site.ID {
				continue
			}
			if row.State != lastState || row.PendingReason != lastReason {
				t.Logf("Web grant +%s state=%s reason=%s", time.Since(savedAt).Round(time.Millisecond), row.State, row.PendingReason)
				lastState, lastReason = row.State, row.PendingReason
			}
			if row.State != "ready" {
				return false
			}
			launch, err = s.StartLaunch(ctx, f.op, site.ID)
			return err == nil
		}
		return false
	}, 25*time.Second, 200*time.Millisecond, "actual agent must acknowledge the new grant")
	address, err := url.Parse(launch.URL)
	require.NoError(t, err)
	require.Equal(t, site.RemoteOrigin, address.Scheme+"://"+address.Host)
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	visit := func(path string, expected int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = address.Host
		for _, cookie := range jar.Cookies(address) {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		gateway.ServeHTTP(rec, req)
		require.Equalf(t, expected, rec.Code, "path %s forwarded=%t error=%s", req.URL.Path, rec.Header().Get("X-Request-ID") != "", http.StatusText(rec.Code))
		jar.SetCookies(address, rec.Result().Cookies())
		return rec.Header().Get("Location")
	}
	first := visit(address.RequestURI(), http.StatusSeeOther)
	gatewayCallback := p.callback(t, first, "gva-site-gateway-"+site.ID)
	login := visit(gatewayCallback, http.StatusSeeOther)
	require.Equal(t, "/site/v17/login", login)
	second := visit(login, http.StatusFound)
	var native nativeOIDCClient
	require.NoError(t, s.DB.First(&native, "site_id = ? AND origin = ?", site.ID, site.LocalOrigin).Error)
	remoteCallback := p.callback(t, second, native.remoteClientID())
	require.Equal(t, "/landing", visit(remoteCallback, http.StatusSeeOther))
	visit(remoteCallback, http.StatusForbidden)
	require.NoError(t, s.Revoke(ctx, 1, grant.ID))
	_, err = s.StartLaunch(ctx, f.op, site.ID)
	require.ErrorIs(t, err, ErrDenied)
	visit("/site/v17/login", http.StatusForbidden)
	t.Log("real gateway and Nightingale browser callbacks, replay and revocation verified with isolated signed tokens")
}
