package sitecontrol

import (
	"fmt"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAutomaticSiteAllocatesOnlyItsOwnVPN(t *testing.T) {
	s := openService(t)
	vpn := vpnConfigForTest(t, nil)
	vpn.managed = &vpnManagedCCD{dir: t.TempDir(), subnet: netip.MustParsePrefix("10.10.12.0/24"), pool: netip.MustParsePrefix("10.10.12.4/30")}
	s.automation = &siteAutomation{vpn: vpn, domain: "sites.example.test", enrollmentOrigin: "https://console.example.test"}
	ctx := t.Context()
	a, err := s.SaveTenant(ctx, 1, Tenant{Name: "Existing customer"})
	require.NoError(t, err)
	existing, err := s.createVPNManagedSite(ctx, vpn, 1, vpnManagedSiteRequest{TenantID: a.ID, TunnelAddress: "10.10.12.4"})
	require.NoError(t, err)
	b, err := s.SaveTenant(ctx, 1, Tenant{Name: "New customer"})
	require.NoError(t, err)
	input := SiteInput{AutoConnect: true, TenantID: a.ID, LocalOrigin: "http://192.168.0.30:17000", Name: "Nightingale", Consent: "approved"}
	first, err := s.SaveSite(ctx, 1, input)
	require.NoError(t, err)
	require.Equal(t, existing.ID, first.VPNSiteID)
	require.Equal(t, "10.10.12.4", first.TunnelAddress)
	require.NotEqual(t, first.ID, first.VPNSiteID)
	require.Equal(t, input.LocalOrigin, first.LocalOrigin)
	require.Regexp(t, "^https://n9e-[a-f0-9]+[.]sites[.]example[.]test$", first.RemoteOrigin)
	require.Empty(t, first.AgentFingerprint)
	require.Empty(t, first.GatewayFingerprint)
	_, err = s.SaveSite(ctx, 1, input)
	require.ErrorIs(t, err, ErrConflict)
	input.TenantID = b.ID
	second, err := s.SaveSite(ctx, 1, input)
	require.NoError(t, err)
	require.Equal(t, "10.10.12.5", second.TunnelAddress)
	require.NotEqual(t, existing.ID, second.VPNSiteID)
	require.NotEqual(t, first.RemoteOrigin, second.RemoteOrigin)
	require.Equal(t, input.LocalOrigin, second.LocalOrigin)
}

func TestAutomaticSiteCanBeEditedWithoutDowngradeOrRetarget(t *testing.T) {
	ctx := t.Context()
	s := openService(t)
	vpn := vpnConfigForTest(t, nil)
	vpn.managed = &vpnManagedCCD{dir: t.TempDir(), subnet: netip.MustParsePrefix("10.0.0.0/24")}
	s.automation = &siteAutomation{vpn: vpn, domain: "sites.example.test", enrollmentOrigin: "https://console.example.test"}
	customer, err := s.SaveTenant(ctx, 1, Tenant{Name: "Test"})
	require.NoError(t, err)
	input := SiteInput{AutoConnect: true, TenantID: customer.ID, Name: "A", Consent: "approved"}
	for _, origin := range []string{"http://example.com", "ftp://10.0.0.1", "http://192.168.0.1:0", "http://admin@10.0.0.1", "https://10.0.0.1/api", "http://169.254.169.254", "http://127.0.0.1"} {
		input.LocalOrigin = origin
		_, err = s.SaveSite(ctx, 1, input)
		require.ErrorIs(t, err, errSiteLAN)
	}
	input.LocalOrigin = "http://192.168.1.1:17000"
	site, err := s.SaveSite(ctx, 1, input)
	require.NoError(t, err)
	input.ID = site.ID
	input.Name = "renamed"
	updated, err := s.SaveSite(ctx, 1, input)
	require.NoError(t, err)
	require.Equal(t, site.RemoteOrigin, updated.RemoteOrigin)
	require.Equal(t, site.VPNSiteID, updated.VPNSiteID)
	require.Empty(t, updated.AgentFingerprint)
	input.RemoteOrigin = "https://foreign.example.test"
	_, err = s.SaveSite(ctx, 1, input)
	require.Error(t, err)
	input.AutoConnect = false
	input.RemoteOrigin = site.RemoteOrigin
	input.AgentFingerprint = fmt.Sprintf("%064d", 1)
	input.GatewayFingerprint = fmt.Sprintf("%064d", 2)
	_, err = s.SaveSite(ctx, 1, input)
	require.ErrorIs(t, err, ErrConflict)
}
