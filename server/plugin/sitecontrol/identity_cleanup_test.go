package sitecontrol

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type testRemover struct {
	clients []string
	people  []string
	failure error
}

func (d *testRemover) RemoveSiteClient(_ context.Context, issuer, client, secret, reg string) error {
	d.clients = append(d.clients, client)
	return d.failure
}
func (d *testRemover) RemoveCustomerEmployee(_ context.Context, issuer, subject, id string) error {
	d.people = append(d.people, id)
	return d.failure
}
func TestCleanupOnSiteAndTenantDelete(t *testing.T) {
	for _, tenant := range []bool{false, true} {
		s := openService(t)
		s.Issuer = testIssuer
		ctx := t.Context()
		input, dir, site := newEmployeeOpening(t, s)
		_, err := s.OpenEmployee(ctx, 1, input, dir)
		require.NoError(t, err)
		row := siteOIDC{SiteID: site.ID, Origin: site.RemoteOrigin, GatewaySecret: "gateway", NightSecret: "night"}
		dual := nativeOIDCClient{SiteID: site.ID, Origin: "http://192.168.0.2", RemoteOrigin: site.RemoteOrigin, Secret: "lan", RemoteSecret: "remote"}
		old := nativeOIDCClient{SiteID: site.ID, Origin: "http://192.168.0.3", RemoteOrigin: site.RemoteOrigin, Secret: "legacy"}
		for _, m := range []any{&row, &dual, &old} {
			require.NoError(t, s.DB.Create(m).Error)
		}
		require.NoError(t, s.registration(site, row.gatewayID(), row.GatewaySecret)("sealed"))
		fail := errors.New("rollback")
		require.ErrorIs(t, s.DB.Transaction(func(tx *gorm.DB) error {
			require.NoError(t, s.queueSiteCleanup(tx, 1, tx.Model(&Site{}).Select("id").Where("id = ?", site.ID)))
			return fail
		}), fail)
		d := new(testRemover)
		require.NoError(t, s.cleanPending(d))
		require.Empty(t, d.clients)
		if tenant {
			require.NoError(t, s.deleteCustomer(ctx, nil, nil, 1, site.TenantID))
		} else {
			require.NoError(t, s.deleteSite(ctx, nil, nil, 1, removalRequest{ID: site.ID, TenantID: site.TenantID}))
		}
		var saved identityResource
		require.NoError(t, s.DB.First(&saved, "id = ?", row.gatewayID()).Error)
		require.True(t, saved.Pending)
		require.Equal(t, "sealed", saved.Registration)
		require.NoError(t, s.cleanPending(d))
		require.ElementsMatch(t, []string{row.gatewayID(), row.nightID(), dual.clientID(), dual.remoteClientID(), strings.Replace(old.clientID(), "n9e-lan-", "n9e-native-", 1)}, d.clients)
		if !tenant {
			require.Empty(t, d.people)
			require.NoError(t, s.deleteEmployee(ctx, 1, removalRequest{ID: input.ID, TenantID: site.TenantID}))
			var queued identityResource
			require.NoError(t, s.DB.First(&queued, "id = ?", input.ID).Error)
			require.ErrorIs(t, system.ReserveCustomerEmployeeIdentity(s.DB, testIssuer, queued.Subject), system.ErrCustomerIdentityConflict)
			d.failure = system.ErrRemovalPermission
			require.NoError(t, s.cleanPending(d))
			var job identityResource
			require.NoError(t, s.DB.First(&job, "id = ?", input.ID).Error)
			require.Equal(t, "permission", job.Problem)
			require.NoError(t, s.DB.Model(&job).Update("retry_at", 0).Error)
			d = &testRemover{}
			require.NoError(t, s.cleanPending(d))
		}
		require.Equal(t, []string{input.ID}, d.people)
		var total int64
		require.NoError(t, s.DB.Model(&identityResource{}).Count(&total).Error)
		require.Zero(t, total)
	}
}
func TestLinkedEmployeeNeverDeletesSharedIdentity(t *testing.T) {
	s, site, employee, _ := removalFixture(t)
	s.Issuer = employee.Issuer
	for _, table := range []string{"site_wechat_sessions", "site_wechat_mini_bindings"} {
		require.NoError(t, s.DB.Exec("CREATE TABLE "+table+"(issuer text, subject text)").Error)
		require.NoError(t, s.DB.Exec("INSERT INTO "+table+" VALUES (?,?), (?,?)", employee.Issuer, employee.Subject, employee.Issuer, "other").Error)
	}
	require.NoError(t, s.DB.Where("id = ?", employee.ID).Delete(&EmployeeOpening{}).Error)
	require.NoError(t, s.deleteEmployee(t.Context(), 2, removalRequest{ID: employee.ID, TenantID: site.TenantID}))
	d := new(testRemover)
	require.NoError(t, s.cleanPending(d))
	require.Empty(t, d.people)
	for _, table := range []string{"site_wechat_sessions", "site_wechat_mini_bindings"} {
		var names []string
		require.NoError(t, s.DB.Table(table).Pluck("subject", &names).Error)
		require.Equal(t, []string{"other"}, names)
	}
}
