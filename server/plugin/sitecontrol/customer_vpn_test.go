package sitecontrol

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestCustomerWithoutVPNCanBeDeletedAndUIDIsGenerated(t *testing.T) {
	ctx := context.Background()
	service := openService(t)
	first, err := service.SaveTenant(ctx, 1, Tenant{Name: "Customer"})
	require.NoError(t, err)
	second, err := service.SaveTenant(ctx, 1, Tenant{Name: "Customer"})
	require.NoError(t, err)
	id, err := uuid.Parse(first.ID)
	require.NoError(t, err)
	require.Equal(t, uuid.Version(4), id.Version())
	require.NotEqual(t, first.ID, second.ID)
	require.NoError(t, service.deleteCustomer(ctx, nil, nil, 1, first.ID))
	require.ErrorIs(t, service.DB.First(&Tenant{}, "id = ?", first.ID).Error, gorm.ErrRecordNotFound)
	require.NoError(t, service.DB.First(&Tenant{}, "id = ?", second.ID).Error)
}

func TestDeleteCustomerRejectsOnlineVPNAndReleasesOfflineAssignment(t *testing.T) {
	ctx := context.Background()
	service := openService(t)
	business := newSite(t, service, strings.Repeat("a", 64), strings.Repeat("b", 64))
	dir, err := os.MkdirTemp("", "vpn-customer-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	cfg := vpnConfigForTest(t, nil)
	cfg.managed = &vpnManagedCCD{dir: dir, subnet: netip.MustParsePrefix("10.253.17.0/24")}
	hub := &vpnHub{dir: dir}
	site, err := service.createVPNManagedSite(ctx, cfg, 1, vpnManagedSiteRequest{TenantID: business.TenantID, TunnelAddress: "10.253.17.12"})
	require.NoError(t, err)
	code, err := service.issueVPNCode(ctx, cfg, 1, site.ID)
	require.NoError(t, err)

	serveCustomerVPN(t, dir, site.ID, []bool{true, true, false, false, false})
	bindings, err := service.customerVPN(ctx, cfg, hub)
	require.NoError(t, err)
	require.Equal(t, []customerVPNBinding{{TenantID: business.TenantID, SiteID: site.ID, Address: site.TunnelAddress, Status: "online"}}, bindings)
	require.ErrorIs(t, service.deleteCustomer(ctx, cfg, hub, 1, business.TenantID), errCustomerVPNOnline)
	require.FileExists(t, filepath.Join(dir, site.ID))
	bindings, err = service.customerVPN(ctx, cfg, hub)
	require.NoError(t, err)
	require.Equal(t, "offline", bindings[0].Status)
	require.NoError(t, service.deleteCustomer(ctx, cfg, hub, 1, business.TenantID))
	require.NoFileExists(t, filepath.Join(dir, site.ID))
	require.ErrorIs(t, service.DB.First(&Tenant{}, "id = ?", business.TenantID).Error, gorm.ErrRecordNotFound)
	require.ErrorIs(t, service.DB.First(&Site{}, "id = ?", business.ID).Error, gorm.ErrRecordNotFound)
	_, err = service.enrollVPN(ctx, cfg, code.Code, site.ID, "")
	require.ErrorIs(t, err, ErrDenied)
}

func serveCustomerVPN(t *testing.T, dir, siteID string, states []bool) {
	t.Helper()
	listener, err := net.Listen("unix", filepath.Join(dir, "management.sock"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for _, connected := range states {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_, _ = bufio.NewReader(conn).ReadString('\n')
			_, _ = fmt.Fprint(conn, "HEADER\tCLIENT_LIST\tCommon Name\tClient ID\tConnected Since (time_t)\tBytes Received\tBytes Sent\n")
			if connected {
				_, _ = fmt.Fprintf(conn, "CLIENT_LIST\t%s\t17\t1700000000\t6\t9\n", siteID)
			}
			_, _ = fmt.Fprint(conn, "END\n")
			_ = conn.Close()
		}
	}()
}
