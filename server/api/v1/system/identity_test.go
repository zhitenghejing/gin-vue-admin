package system

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	services "github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestIdentityOriginAndCookies(t *testing.T) {
	previous := global.GVA_CONFIG.Identity
	t.Cleanup(func() { global.GVA_CONFIG.Identity = previous })
	global.GVA_CONFIG.Identity.FrontendURL = "https://app.example/#/auth/callback"
	global.GVA_CONFIG.Identity.RedirectURL = "https://app.example/api/admin/auth/callback"
	for _, origin := range []string{"", "null", "http://app.example", "https://app.example.evil", "https://app.example/", "https://user@app.example", "https://app.example?x=1"} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/admin/auth/refresh", nil)
		c.Request.Header.Set("Origin", origin)
		require.False(t, identitySameOrigin(c), origin)
	}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/admin/auth/refresh", nil)
	c.Request.Header.Set("Origin", "https://app.example")
	require.True(t, identitySameOrigin(c))
	identityCookie(c, identityRefreshCookie, "credential", 300)
	cookies := recorder.Result().Cookies()
	require.Len(t, cookies, 1)
	require.True(t, cookies[0].HttpOnly)
	require.True(t, cookies[0].Secure)
	require.Equal(t, http.SameSiteLaxMode, cookies[0].SameSite)
	require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
}

func TestIdentityLANLoginStartsOnCanonicalHTTPSOrigin(t *testing.T) {
	previous := global.GVA_CONFIG.Identity
	t.Cleanup(func() { global.GVA_CONFIG.Identity = previous })
	global.GVA_CONFIG.Identity.Enabled = true
	global.GVA_CONFIG.Identity.RedirectURL = "https://preview.example/api/admin/auth/callback"
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "http://192.168.0.152:30411/admin/auth/login?untrusted=value", nil)
	new(IdentityApi).IdentityLogin(c)
	require.Equal(t, http.StatusFound, recorder.Code)
	require.Equal(t, "https://preview.example/api/admin/auth/login", recorder.Header().Get("Location"))
	require.Empty(t, recorder.Result().Cookies(), "the transaction cookie must be issued on the canonical origin")
}

func TestIdentityExpiredBrowserCallbackReturnsToRetryPage(t *testing.T) {
	previous := global.GVA_CONFIG.Identity
	t.Cleanup(func() { global.GVA_CONFIG.Identity = previous })
	global.GVA_CONFIG.Identity.Enabled = true
	global.GVA_CONFIG.Identity.FrontendURL = "https://preview.example/#/auth/callback"
	for _, tc := range []struct {
		accept   string
		status   int
		location string
	}{
		{"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", http.StatusFound, "https://preview.example/#/auth/callback?failed=1"},
		{"application/json", http.StatusUnauthorized, ""},
	} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/admin/auth/callback?error=access_denied", nil)
		c.Request.Header.Set("Accept", tc.accept)
		new(IdentityApi).IdentityCallback(c)
		require.Equal(t, tc.status, recorder.Code)
		require.Equal(t, tc.location, recorder.Header().Get("Location"))
		require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
		require.Equal(t, "no-referrer", recorder.Header().Get("Referrer-Policy"))
	}
}

func TestIdentityBrowserCookiesAreScopedToEachTransaction(t *testing.T) {
	first, second := [32]byte{1}, [32]byte{2}
	firstState := base64.RawURLEncoding.EncodeToString(first[:])
	secondState := base64.RawURLEncoding.EncodeToString(second[:])
	require.NotEmpty(t, identityBrowserCookieName(firstState))
	require.NotEmpty(t, identityBrowserCookieName(secondState))
	require.NotEqual(t, identityBrowserCookieName(firstState), identityBrowserCookieName(secondState))
	require.Empty(t, identityBrowserCookieName(firstState[:len(firstState)-1]+"\r"))
}

func TestIdentityServiceUnavailableOffersBrowserRetry(t *testing.T) {
	previous := global.GVA_CONFIG.Identity
	t.Cleanup(func() { global.GVA_CONFIG.Identity = previous })
	global.GVA_CONFIG.Identity.Enabled = true
	global.GVA_CONFIG.Identity.FrontendURL = "https://preview.example/#/login"
	for _, tc := range []struct {
		accept   string
		status   int
		location string
	}{
		{"text/html,application/xhtml+xml", http.StatusFound, "https://preview.example/#/auth/callback?failed=1&reason=unavailable"},
		{"application/json", http.StatusServiceUnavailable, ""},
	} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/admin/auth/login", nil)
		c.Request.Header.Set("Accept", tc.accept)
		identityNavigationFailure(c, services.ErrIdentityUnavailable)
		require.Equal(t, tc.status, recorder.Code)
		require.Equal(t, tc.location, recorder.Header().Get("Location"))
	}
}
