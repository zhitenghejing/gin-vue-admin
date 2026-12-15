package sitecontrol

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAutomaticOneCodePairAndRenew(t *testing.T) {
	f := automaticAPI(t)
	site := f.add(t)
	cfg := &f.api.service.automation.settings
	cfg.VPNSocket, cfg.BridgeControlPort, cfg.BridgeIssuerPort = "/private/vpn.sock", 31445, 31446
	code := f.code(t, site)
	parts := strings.Split(code, ".")
	require.Len(t, parts, 3)
	require.Len(t, parts[0], 43)
	require.Equal(t, "v2", parts[1])
	origin, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	require.NoError(t, err)
	require.Equal(t, "https://console.example.test:8443", string(origin))

	var status map[string]any
	f.call(t, "site-control/vpn/status?siteId="+site.VPNSiteID, nil, &status)
	require.Equal(t, string(origin), status["enrollmentOrigin"])
	require.NotContains(t, status, "code")
	input, _ := installRequest(t, code)
	for _, wrong := range []string{parts[0], parts[0] + ".v2." + base64.RawURLEncoding.EncodeToString([]byte("https://wrong.example.test")), code + ".extra"} {
		input["code"] = wrong
		require.NotZero(t, f.call(t, "site-vpn/enroll", input, nil))
	}
	input["code"] = code
	type envelope struct {
		SiteAccess   map[string]any
		RenewalToken string
	}
	check := func(out envelope) {
		require.Equal(t, "10.10.12.0/24", out.SiteAccess["vpnSubnet"])
		require.Equal(t, "10.10.12.1:31445", out.SiteAccess["controlTarget"])
		require.Equal(t, "10.10.12.1:31446", out.SiteAccess["issuerTarget"])
		require.Equal(t, status["issuerTarget"], out.SiteAccess["issuerTarget"])
		require.Equal(t, status["controlTarget"], out.SiteAccess["controlTarget"])
		require.Equal(t, site.ID, out.SiteAccess["siteId"])
		require.NotContains(t, out.SiteAccess, "vpnSocket")
	}
	var paired, renewed envelope
	f.call(t, "site-vpn/enroll", input, &paired)
	check(paired)
	require.NotZero(t, f.call(t, "site-vpn/enroll", input, nil))
	delete(input, "code")
	input["renewalToken"] = paired.RenewalToken
	f.call(t, "site-vpn/renew", input, &renewed)
	check(renewed)
}

func TestAutomaticDirectConnectionOmitsVPNBridge(t *testing.T) {
	f := automaticAPI(t)
	site := f.add(t)
	input, _ := installRequest(t, f.code(t, site))
	var response struct{ SiteAccess map[string]any }
	f.call(t, "site-vpn/enroll", input, &response)
	require.NotEmpty(t, response.SiteAccess["controlOrigin"])
	for _, field := range []string{"vpnSubnet", "controlTarget", "issuerTarget"} {
		require.NotContains(t, response.SiteAccess, field)
	}
}

func TestAutomaticCodeUsesOnlyConfiguredHTTPSCallback(t *testing.T) {
	require.Equal(t, "https://console.example.test:30414", enrollmentOrigin("https://Console.example.test:30414/api/admin/auth/callback"))
	for _, invalid := range []string{
		"http://gva.example.test/api/admin/auth/callback", "https://user@console.test/api/admin/auth/callback",
		"https://console.test:65536/api/admin/auth/callback", "https://console.test:0/api/admin/auth/callback",
		"https://console.test/api/admin/auth/callback?redirect=example.com", "https://console.test/not-a-callback",
	} {
		require.Empty(t, enrollmentOrigin(invalid))
	}
	f := automaticAPI(t)
	site := f.add(t)
	code := f.code(t, site)
	input, _ := installRequest(t, code)
	f.api.service.automation.enrollmentOrigin = "https://changed.test"
	require.NotZero(t, f.call(t, "site-vpn/enroll", input, nil))
	f.api.service.automation.enrollmentOrigin = ""
	require.NotZero(t, f.call(t, "site-control/vpn/code", map[string]string{"siteId": site.VPNSiteID}, nil))
	require.Nil(t, f.current(t).AccessExpiresAt)
}

// A connector already paired for VPN alone must not consume another
// tenant's access code or lose its original credential on a typo.
func TestAutomaticCodeUpgradesExistingVPNAndProtectsSameMachine(t *testing.T) {
	f := automaticAPI(t)
	ctx := t.Context()
	s, cfg := f.api.service, f.api.vpn
	previous, err := s.createVPNManagedSite(ctx, cfg, 1, vpnManagedSiteRequest{TenantID: f.tenant.ID, TunnelAddress: "10.10.12.4"})
	require.NoError(t, err)
	seed, err := s.issueVPNCode(ctx, cfg, 1, previous.ID)
	require.NoError(t, err)
	require.NotContains(t, seed.Code, ".v2.")
	req, _ := installRequest(t, seed.Code)
	var vpnOnly pairReply
	f.call(t, "site-vpn/enroll", req, &vpnOnly)
	require.Nil(t, vpnOnly.SiteAccess)
	site := f.add(t)
	require.Equal(t, previous.ID, site.VPNSiteID)
	code := f.code(t, site)
	req["code"] = code
	req["expectedSiteId"] = site.ID // business and VPN IDs are distinct
	require.NotZero(t, f.call(t, "site-vpn/enroll", req, nil))
	require.Nil(t, f.current(t).AccessExpiresAt)
	var state vpnStatus
	f.call(t, "site-control/vpn/status?siteId="+previous.ID, nil, &state)
	require.True(t, state.Enrolled)
	require.NotNil(t, state.CodeExpiresAt)
	req["expectedSiteId"] = previous.ID
	var upgraded pairReply
	f.call(t, "site-vpn/enroll", req, &upgraded)
	require.NotNil(t, upgraded.SiteAccess)
	require.Equal(t, vpnOnly.TunnelAddress, upgraded.TunnelAddress)
	grant := f.grant(t, site)
	req["code"] = f.code(t, site)
	var again pairReply
	f.call(t, "site-vpn/enroll", req, &again)
	require.Equal(t, upgraded.SiteAccess.IngressCaPem, again.SiteAccess.IngressCaPem)
	history, total, err := s.GrantHistory(ctx, grant.ID, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.True(t, history[0].Active)
}
