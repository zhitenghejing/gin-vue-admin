package sitecontrol

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func removalFixture(t *testing.T) (Service, Site, Person, Grant) {
	t.Helper()
	s := openService(t)
	site := newSite(t, s, strings.Repeat("a", 64), strings.Repeat("b", 64))
	employee, err := s.SavePerson(t.Context(), 1, Person{Name: "Employee", Kind: Employee, TenantID: site.TenantID, Issuer: "https://test.invalid", Subject: "staff", Active: true})
	require.NoError(t, err)
	grant := Grant{ID: uuid.NewString(), TenantID: site.TenantID, SiteID: site.ID, PersonID: employee.ID, Channel: Mobile, Version: 1, Active: true}
	for _, row := range []any{&grant, &Launch{Digest: "launch", GrantID: grant.ID}, &LaunchReceipt{RequestID: "receipt", GrantID: grant.ID}, &customerSiteSession{Digest: "session", PersonID: employee.ID},
		&EmployeeOpening{EmployeeBasics: EmployeeBasics{ID: employee.ID, TenantID: site.TenantID, Username: "staff"}, State: openingReady}} {
		require.NoError(t, s.DB.Create(row).Error)
	}
	return s, site, employee, grant
}

func checkRemovedAccess(t *testing.T, s Service, g Grant) {
	t.Helper()
	for _, row := range []any{&Grant{}, &Launch{}, &LaunchReceipt{}, &customerSiteSession{}} {
		var count int64
		require.NoError(t, s.DB.Model(row).Count(&count).Error)
		require.Zero(t, count)
	}
	require.NoError(t, s.DB.First(&GrantRevision{}, "grant_id = ? AND version = ? AND active = ?", g.ID, 2, false).Error)
	require.NoError(t, s.DB.First(&Audit{}, "grant_id = ? AND action = ?", g.ID, "grant.revoke").Error)
}

func TestDeleteEmployeeUpdatesSnapshotAndRetainsAudit(t *testing.T) {
	s, site, employee, grant := removalFixture(t)
	ctx := t.Context()
	request := removalRequest{ID: employee.ID, TenantID: site.TenantID}
	before, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Len(t, before.People, 1)
	require.NoError(t, s.deleteEmployee(ctx, 3, request))
	after, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Equal(t, before.Version+1, after.Version)
	require.Empty(t, after.People)
	require.Empty(t, after.Grants)
	require.NoError(t, s.DB.First(&Audit{}, "person_id = ? AND action = ? AND actor_id = ?", employee.ID, "person.delete", 3).Error)
	require.ErrorIs(t, s.DB.First(&EmployeeOpening{}, "id = ?", employee.ID).Error, gorm.ErrRecordNotFound)
	checkRemovedAccess(t, s, grant)
	require.ErrorIs(t, s.deleteEmployee(ctx, 3, request), gorm.ErrRecordNotFound)
}

func TestDeleteSiteKeepsCustomerEmployeesAssignmentsAndIndependentVPN(t *testing.T) {
	s, site, employee, grant := removalFixture(t)
	vpn := vpnManagedSite{ID: uuid.NewString(), TenantID: site.TenantID, TunnelAddress: "10.10.12.5"}
	require.NoError(t, s.DB.Create(&vpn).Error)
	require.NoError(t, s.DB.Create(&CustomerAssignment{TenantID: site.TenantID, AdminUserID: 2, Active: true}).Error)
	require.NoError(t, s.deleteSite(t.Context(), nil, nil, 3, removalRequest{ID: site.ID, TenantID: site.TenantID}))
	require.ErrorIs(t, s.DB.First(&Site{}, "id = ?", site.ID).Error, gorm.ErrRecordNotFound)
	require.ErrorIs(t, s.DB.First(&MachineIdentity{}, "site_id = ?", site.ID).Error, gorm.ErrRecordNotFound)
	require.NoError(t, s.DB.First(&Tenant{}, "id = ?", site.TenantID).Error)
	require.NoError(t, s.DB.First(&CustomerAssignment{}, "tenant_id = ?", site.TenantID).Error)
	require.NoError(t, s.DB.First(&vpnManagedSite{}, "id = ?", vpn.ID).Error)
	require.NoError(t, s.DB.First(&Person{}, "id = ?", employee.ID).Error)
	require.NoError(t, s.DB.First(&Audit{}, "site_id = ? AND action = ?", site.ID, "site.delete").Error)
	checkRemovedAccess(t, s, grant)
}

func TestRemovalRejectsWrongCustomerEngineerAndPendingReset(t *testing.T) {
	s, site, employee, _ := removalFixture(t)
	ctx := t.Context()
	other, err := s.SaveTenant(ctx, 1, Tenant{Name: "Other"})
	require.NoError(t, err)
	require.ErrorIs(t, s.deleteSite(ctx, nil, nil, 1, removalRequest{ID: site.ID, TenantID: other.ID}), ErrDenied)
	require.ErrorIs(t, s.deleteEmployee(ctx, 1, removalRequest{ID: employee.ID, TenantID: other.ID}), ErrDenied)
	engineer := Person{ID: uuid.NewString(), Kind: Engineer, Subject: "engineer"}
	require.NoError(t, s.DB.Create(&engineer).Error)
	require.ErrorIs(t, s.deleteEmployee(ctx, 1, removalRequest{ID: engineer.ID, TenantID: site.TenantID}), ErrDenied)
	require.NoError(t, s.DB.Model(&employee).Update("password_reset_pending", true).Error)
	require.ErrorIs(t, s.deleteEmployee(ctx, 1, removalRequest{ID: employee.ID, TenantID: site.TenantID}), errEmployeeBusy)
	require.NoError(t, s.DB.First(&Grant{}, "active = ?", true).Error)
}

func TestDeleteAutomaticSiteRequiresOfflineVPNAndRollsBack(t *testing.T) {
	s := openService(t)
	ctx := t.Context()
	cfg := vpnConfigForTest(t, nil)
	dir := t.TempDir()
	cfg.managed = &vpnManagedCCD{dir: dir, subnet: netip.MustParsePrefix("10.10.12.0/24"), pool: netip.MustParsePrefix("10.10.12.4/30")}
	s.automation = &siteAutomation{vpn: cfg, domain: "sites.example.test", enrollmentOrigin: "https://console.example.test"}
	tenant, err := s.SaveTenant(ctx, 1, Tenant{Name: "Customer"})
	require.NoError(t, err)
	site, err := s.SaveSite(ctx, 1, SiteInput{AutoConnect: true, TenantID: tenant.ID, LocalOrigin: "http://192.168.0.30:17000", Name: "Night", Consent: "approved"})
	require.NoError(t, err)
	request := removalRequest{ID: site.ID, TenantID: tenant.ID}
	require.NoError(t, cfg.managed.ensure(site.VPNSiteID, site.TunnelAddress))
	require.ErrorIs(t, s.deleteSite(ctx, cfg, nil, 1, request), errVPNHubUnavailable)
	hub := &vpnHub{dir: dir}
	serveCustomerVPN(t, dir, site.VPNSiteID, []bool{true, false, true, false, false})
	require.ErrorIs(t, s.deleteSite(ctx, cfg, hub, 1, request), errCustomerVPNOnline)
	require.ErrorIs(t, s.deleteSite(ctx, cfg, hub, 1, request), errCustomerVPNOnline)
	require.FileExists(t, dir+"/"+site.VPNSiteID)
	require.NoError(t, s.DB.First(&siteInstallation{}, "site_id = ?", site.ID).Error)
	require.NoError(t, s.deleteSite(ctx, cfg, hub, 1, request))
	require.NoFileExists(t, dir+"/"+site.VPNSiteID)
	require.ErrorIs(t, s.DB.First(&vpnManagedSite{}, "id = ?", site.VPNSiteID).Error, gorm.ErrRecordNotFound)
	require.ErrorIs(t, s.DB.First(&siteInstallation{}, "site_id = ?", site.ID).Error, gorm.ErrRecordNotFound)
}
