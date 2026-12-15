package sitecontrol

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestVPNServerSelectionRequiresReachableApprovedProfile(t *testing.T) {
	ctx := context.Background()
	service := openService(t)
	dir, err := os.MkdirTemp("", "vpn-server-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	settings := vpnHubSettings{Ping: 10, Timeout: 60, Verb: 3}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "settings.conf"), settings.render(), 0600))
	listener, err := net.Listen("unix", filepath.Join(dir, "management.sock"))
	require.NoError(t, err)
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			if command, _ := bufio.NewReader(conn).ReadString('\n'); command == "status 3\n" {
				_, _ = fmt.Fprint(conn, "HEADER\tCLIENT_LIST\tCommon Name\tClient ID\tConnected Since (time_t)\tBytes Received\tBytes Sent\nEND\n")
			}
			_ = conn.Close()
		}
	}()
	file := filepath.Join(dir, "profiles.json")
	profiles := fmt.Sprintf(`[
		{"id":"shared","label":"Shared","remoteHost":"vpn.example.com","remotePort":1194,"protocol":"udp","controlDir":%q},
		{"id":"second","label":"Second","remoteHost":"vpn2.example.com","remotePort":443,"protocol":"tcp","controlDir":%q},
		{"id":"offline","label":"Offline","remoteHost":"vpn3.example.com","remotePort":1194,"protocol":"udp","controlDir":%q}
	]`, dir, dir, filepath.Join(dir, "missing"))
	require.NoError(t, os.WriteFile(file, []byte(profiles), 0600))
	catalog, err := loadVPNServerCatalog(file)
	require.NoError(t, err)
	initial, err := catalog.overview(ctx, service.DB)
	require.NoError(t, err)
	require.Len(t, initial.Connection.Profiles, 3)
	require.False(t, initial.Enabled)
	require.ErrorIs(t, catalog.selectProfile(ctx, service.DB, 1, "unknown", ""), ErrInvalid)
	require.ErrorIs(t, catalog.selectProfile(ctx, service.DB, 1, "offline", ""), errVPNHubUnavailable)
	require.NoError(t, catalog.selectProfile(ctx, service.DB, 1, "shared", ""))
	require.ErrorIs(t, catalog.selectProfile(ctx, service.DB, 1, "second", ""), ErrConflict)
	require.ErrorIs(t, catalog.selectProfile(ctx, service.DB, 1, "offline", "shared"), errVPNHubUnavailable)
	view, err := catalog.overview(ctx, service.DB)
	require.NoError(t, err)
	require.True(t, view.Enabled)
	require.Equal(t, "shared", view.Connection.SelectedID)
	require.Equal(t, settings, view.Config.vpnHubSettings)
	require.Nil(t, view.Enrollment)
	response, err := json.Marshal(view)
	require.NoError(t, err)
	require.NotContains(t, string(response), dir)
	require.NoError(t, listener.Close())
	offline, err := catalog.overview(ctx, service.DB)
	require.NoError(t, err)
	require.Equal(t, "shared", offline.Connection.SelectedID)
	require.True(t, offline.Connection.Unavailable)
	require.False(t, offline.Enabled)
}

func TestSharedVPNProfileIssuesCodesInItsOwnPool(t *testing.T) {
	ctx := context.Background()
	service := openService(t)
	dir := t.TempDir()
	registry := vpnConfigForTest(t, nil).vpnFileConfig
	registry.ManagedSubnet = "10.253.217.0/24"
	registry.ManagedCCDDir = dir
	registry.ManagedPool = "10.253.217.192/27"
	registryFile := filepath.Join(dir, "enrollment.json")
	doc, err := json.Marshal(registry)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(registryFile, doc, 0600))
	profiles := filepath.Join(dir, "profiles.json")
	config := fmt.Sprintf(`[{"id":"shared","label":"Shared","remoteHost":"vpn.example.com","remotePort":1194,"protocol":"udp","controlDir":%q,"enrollmentFile":%q}]`, dir, registryFile)
	require.NoError(t, os.WriteFile(profiles, []byte(config), 0600))
	catalog, err := loadVPNServerCatalog(profiles)
	require.NoError(t, err)
	require.Equal(t, "shared", catalog.enrollmentID)
	api := API{vpn: catalog.enrollment, vpnServers: catalog}
	require.Nil(t, api.hub)
	require.Same(t, catalog.hubs["shared"], api.enrollmentHub())
	tenant, err := service.SaveTenant(ctx, 1, Tenant{Name: "Shared VPN customer"})
	require.NoError(t, err)
	input := vpnManagedSiteRequest{TenantID: tenant.ID, TunnelAddress: "10.253.217.11"}
	_, err = service.createVPNManagedSite(ctx, catalog.enrollment, 1, input)
	require.ErrorIs(t, err, errVPNTunnelAddress)
	foreignFile := filepath.Join(dir, uuid.NewString())
	foreign := []byte("ifconfig-push 10.253.217.193 255.255.255.0\n")
	require.NoError(t, os.WriteFile(foreignFile, foreign, 0600))
	input.TunnelAddress = "10.253.217.193"
	_, err = service.createVPNManagedSite(ctx, catalog.enrollment, 1, input)
	require.ErrorIs(t, err, errVPNAddressInUse)
	input.TunnelAddress = "10.253.217.192"
	site, err := service.createVPNManagedSite(ctx, catalog.enrollment, 1, input)
	require.NoError(t, err)
	code, err := service.issueVPNCode(ctx, catalog.enrollment, 1, site.ID)
	require.NoError(t, err)
	require.NotEmpty(t, code.Code)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	csr := testVPNCSR(t, key)
	issued, err := service.enrollVPN(ctx, catalog.enrollment, code.Code, site.ID, csr)
	require.NoError(t, err)
	require.Equal(t, "10.253.217.192", issued.TunnelAddress)
	require.Equal(t, "vpn.example.com", issued.RemoteHost)
	require.NotEmpty(t, issued.CertificatePEM)
	_, err = service.enrollVPN(ctx, catalog.enrollment, code.Code, site.ID, csr)
	require.ErrorIs(t, err, ErrDenied)
	profile, err := os.ReadFile(filepath.Join(dir, site.ID))
	require.NoError(t, err)
	require.Equal(t, managedCCDHeader+"ifconfig-push 10.253.217.192 255.255.255.0\n", string(profile))
	unchanged, err := os.ReadFile(foreignFile)
	require.NoError(t, err)
	require.Equal(t, foreign, unchanged)
}
