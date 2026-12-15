package sitecontrol

import (
	"bufio"
	"fmt"
	"net"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func (f *autoFixture) current(t *testing.T) Site {
	t.Helper()
	var overview Overview
	f.call(t, "site-control/overview", nil, &overview)
	require.Len(t, overview.Sites, 1)
	return overview.Sites[0]
}

func TestAutomaticOldVPNTokenCannotClaimNewBusinessSite(t *testing.T) {
	f := automaticAPI(t)
	s, cfg := f.api.service, f.api.vpn
	old, err := s.createVPNManagedSite(t.Context(), cfg, 1, vpnManagedSiteRequest{TenantID: f.tenant.ID, TunnelAddress: "10.10.12.4"})
	require.NoError(t, err)
	seed, err := s.issueVPNCode(t.Context(), cfg, 1, old.ID)
	require.NoError(t, err)
	input, _ := installRequest(t, seed.Code)
	var previous pairReply
	f.call(t, "site-vpn/enroll", input, &previous)
	require.Nil(t, previous.SiteAccess)
	obsolete, err := s.issueVPNCode(t.Context(), cfg, 1, old.ID)
	require.NoError(t, err)
	site := f.add(t)
	require.Equal(t, old.ID, site.VPNSiteID)
	input["code"] = obsolete.Code
	require.NotZero(t, f.call(t, "site-vpn/enroll", input, nil))
	delete(input, "code")
	input["renewalToken"] = previous.RenewalToken
	var renewed pairReply
	f.call(t, "site-vpn/renew", input, &renewed)
	require.Nil(t, renewed.SiteAccess)
	require.Nil(t, f.current(t).AccessExpiresAt)
	f.pair(t, site)
	require.NotZero(t, f.call(t, "site-vpn/renew", input, nil))
}

func TestAutomaticProvisionRetryAndManagedSiteStatus(t *testing.T) {
	f := automaticAPI(t)
	s := f.api.service
	site, err := s.SaveSite(t.Context(), 1, SiteInput{AutoConnect: true, TenantID: f.tenant.ID, Name: "demo", LocalOrigin: "http://10.0.0.10", Consent: "approved"})
	require.NoError(t, err)
	// Enrollment is independent of the gateway and of manual SSO.
	pending := f.code(t, site)
	var before map[string]any
	f.call(t, "site-control/vpn/status?siteId="+site.VPNSiteID, nil, &before)
	require.NotEmpty(t, before["codeExpiresAt"])
	require.Empty(t, before["accessExpiresAt"])
	require.True(t, before["autoConnect"].(bool))
	credentials, _ := installRequest(t, pending)
	f.call(t, "site-vpn/enroll", credentials, &pairReply{})
	require.Zero(t, f.call(t, "site-control/site/oidc", map[string]string{"siteId": site.ID}, nil))
	require.True(t, f.current(t).OIDCReady)
	rec := httptest.NewRecorder()
	f.engine.ServeHTTP(rec, httptest.NewRequest("GET", "/api/site-control/site/oidc?siteId="+site.ID, nil))
	require.Equal(t, 404, rec.Code)
	var after map[string]any
	f.call(t, "site-control/vpn/status?siteId="+site.VPNSiteID, nil, &after)
	require.Empty(t, after["codeExpiresAt"])
	require.NotEmpty(t, after["accessExpiresAt"])
	ackReady(t, s, site.ID, []int64{7})
	var status vpnStatus
	f.call(t, "site-control/vpn/status?siteId="+site.VPNSiteID, nil, &status)
	require.True(t, status.Enrolled)
	require.True(t, status.Healthy)
	require.True(t, status.GatewayHealthy)
}

func TestAutomaticDisconnectRevokesCredentialsAndRebindsOnNewAddress(t *testing.T) {
	f := automaticAPI(t)
	s, cfg := f.api.service, f.api.vpn
	site := f.add(t)
	first, req := f.pair(t, site)
	f.grant(t, site)
	dir := t.TempDir()
	hub := &vpnHub{dir: dir}
	ctx := t.Context()
	require.ErrorIs(t, s.removeVPNHubSite(ctx, cfg, hub, 1, site.VPNSiteID), errVPNHubUnavailable)
	require.NotNil(t, f.current(t).AccessExpiresAt)
	listener, err := net.Listen("unix", filepath.Join(dir, "management.sock"))
	require.NoError(t, err)
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = bufio.NewReader(conn).ReadString('\n')
		_, _ = fmt.Fprint(conn, "HEADER\tCLIENT_LIST\tCommon Name\tClient ID\tConnected Since (time_t)\tBytes Received\tBytes Sent\nEND\n")
	}()
	require.NoError(t, s.removeVPNHubSite(ctx, cfg, hub, 1, site.VPNSiteID))
	now := f.current(t)
	require.Empty(t, now.VPNSiteID)
	require.Nil(t, now.AccessExpiresAt)
	require.Empty(t, now.AgentFingerprint)
	require.NotZero(t, f.call(t, "site-vpn/renew", req, nil))
	probe := httptest.NewRequest("GET", "https://control.example.test/", nil)
	probe.TLS = testMachine(t, first.SiteAccess.ControlCaPem, first.SiteAccess.AgentCertPem)
	_, err = s.AuthenticateSite(probe, false)
	require.ErrorIs(t, err, ErrDenied)
	newVPN, err := s.createVPNManagedSite(ctx, cfg, 1, vpnManagedSiteRequest{TenantID: site.TenantID, TunnelAddress: "10.10.12.25"})
	require.NoError(t, err)
	now = f.current(t)
	require.Equal(t, newVPN.ID, now.VPNSiteID)
	require.Equal(t, site.ID, now.ID)
	paired, _ := f.pair(t, now)
	require.Equal(t, newVPN.TunnelAddress, paired.TunnelAddress)
	require.Equal(t, site.ID, paired.SiteAccess.SiteID)
	_, err = s.StartLaunch(ctx, f.op, site.ID)
	require.Error(t, err)
}
