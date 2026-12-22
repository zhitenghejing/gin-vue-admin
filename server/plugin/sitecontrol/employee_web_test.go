package sitecontrol

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func employeeWebFixture(t *testing.T) (Service, Site, GrantInput) {
	t.Helper()
	ctx := t.Context()
	s := openService(t)
	s.Issuer = testIssuer
	employee, dir, site := newEmployeeOpening(t, s)
	_, err := s.OpenEmployee(ctx, 1, employee, dir)
	require.NoError(t, err)
	require.NoError(t, s.DB.Model(&site).Update("approved_group_ids", "[7,8]").Error)
	site, err = siteByID(s.DB, site.ID)
	require.NoError(t, err)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Healthy: true, LocalWebScope: true, Version: site.Version, GroupIDs: []int64{7, 9}}))
	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, true, true))
	return s, site, GrantInput{SelectedGroupIDs: []int64{7}, ExpectedSiteVersion: site.Version, ExpectedGroups: []int64{7}, PersonID: employee.ID, SiteID: site.ID, Channel: Web, StartsAt: time.Now().Add(-time.Minute), EndsAt: time.Now().Add(time.Hour)}
}

func TestEmployeeWebUsesApprovedGroupsEvenWhenLocalReady(t *testing.T) {
	s, site, in := employeeWebFixture(t)
	g, err := s.SaveGrant(t.Context(), 1, in)
	require.NoError(t, err)
	require.Empty(t, g.WebScope)
	require.Equal(t, []int64{7}, g.GroupIDs)
	snap, err := s.Snapshot(t.Context(), site.ID)
	require.NoError(t, err)
	require.Len(t, snap.Grants, 1)
	require.Empty(t, snap.Grants[0].WebScope)
	require.Equal(t, []int64{7}, snap.Grants[0].GroupIDs)
}

func TestEmployeeWebRequiresConfirmedRange(t *testing.T) {
	s, site, in := employeeWebFixture(t)
	ctx := t.Context()
	for _, tc := range []struct {
		scope   string
		groups  []int64
		problem error
	}{
		{SiteLocalWebScope, nil, ErrInvalid}, {"", nil, ErrConflict}, {"", []int64{9}, ErrConflict}, {"", []int64{7, 7}, ErrConflict},
	} {
		in.WebScope, in.ExpectedGroups = tc.scope, tc.groups
		_, err := s.SaveGrant(ctx, 1, in)
		require.ErrorIs(t, err, tc.problem)
		_, err = s.SaveCustomerGrants(ctx, 1, CustomerGrantInput{TenantID: site.TenantID, SiteID: site.ID, Channel: Web, ExpectedPeople: []string{in.PersonID}, ExpectedGroups: tc.groups, WebScope: tc.scope, ExpectedSiteVersion: site.Version, StartsAt: in.StartsAt, EndsAt: in.EndsAt})
		require.ErrorIs(t, err, tc.problem)
	}
	in.ExpectedGroups = []int64{7}
	require.NoError(t, s.DB.Model(&site).Update("scope_review_required", true).Error)
	_, err := s.SaveGrant(ctx, 1, in)
	require.ErrorIs(t, err, ErrDenied)
	require.NoError(t, s.DB.Model(&site).Updates(map[string]any{"scope_review_required": false, "approved_group_ids": "[]"}).Error)
	in.ExpectedGroups = []int64{7, 9}
	_, err = s.SaveGrant(ctx, 1, in)
	require.ErrorIs(t, err, ErrDenied)
	snap, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Empty(t, snap.Grants)
	require.Equal(t, site.Version, snap.Version)
}

func TestEmployeeWebLegacyNeedsExplicitReconfirmation(t *testing.T) {
	s, site, in := employeeWebFixture(t)
	ctx := t.Context()
	g, err := s.SaveGrant(ctx, 1, in)
	require.NoError(t, err)
	// Simulate a pre-fix record and an old ready receipt.
	require.NoError(t, s.DB.Model(&g).Updates(map[string]any{"web_scope": SiteLocalWebScope, "group_ids": "[]"}).Error)
	require.NoError(t, s.DB.Model(&GrantRevision{}).Where("grant_id = ?", g.ID).Updates(map[string]any{"web_scope": SiteLocalWebScope, "group_ids": "[]"}).Error)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: g.SiteVersion, Healthy: true, LocalWebScope: true, GroupIDs: []int64{7, 9}, ReadyGrantIDs: []string{g.ID}}))
	snap, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Empty(t, snap.Grants)
	items, err := s.ChannelSites(ctx, in.PersonID, Web)
	require.NoError(t, err)
	require.Empty(t, items)
	ackReady(t, s, site.ID, []int64{7, 8, 9})
	in.ExpectedGroups = []int64{7, 8}
	in.GrantID, in.ExpectedVersion, in.ExpectedSiteVersion = g.ID, g.Version, snap.Version
	_, err = s.SaveGrant(ctx, 1, in)
	require.ErrorIs(t, err, ErrConflict)
	in.UpdateScope = true
	fixed, err := s.SaveGrant(ctx, 1, in)
	require.NoError(t, err)
	require.Equal(t, g.ID, fixed.ID)
	require.Equal(t, g.Version+1, fixed.Version)
	require.Empty(t, fixed.WebScope)
	require.Equal(t, []int64{7}, fixed.GroupIDs)
	history, n, err := s.GrantHistory(ctx, g.ID, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	require.Equal(t, SiteLocalWebScope, history[1].WebScope)
	items, err = s.ChannelSites(ctx, in.PersonID, Web)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "syncing", items[0].State)
	ackReady(t, s, site.ID, []int64{7, 8, 9}, g.ID)
	items, err = s.ChannelSites(ctx, in.PersonID, Web)
	require.NoError(t, err)
	require.Equal(t, "ready", items[0].State)
	require.NoError(t, s.Revoke(ctx, 1, g.ID))
	in.ExpectedSiteVersion, in.ExpectedVersion = fixed.SiteVersion+1, fixed.Version+1
	_, err = s.SaveGrant(ctx, 1, in)
	require.ErrorIs(t, err, ErrConflict)
	in.Restore = true
	restored, err := s.SaveGrant(ctx, 1, in)
	require.NoError(t, err)
	require.Equal(t, []int64{7}, restored.GroupIDs)
}

func TestEmployeeWebOverviewIgnoresIncompatibleReceipt(t *testing.T) {
	f := automaticAPI(t)
	s := f.api.service
	ctx := t.Context()
	employee, dir, site := newEmployeeOpening(t, s)
	_, err := s.OpenEmployee(ctx, 1, employee, dir)
	require.NoError(t, err)
	site, err = siteByID(s.DB, site.ID)
	require.NoError(t, err)
	g := Grant{ID: uuid.NewString(), SiteID: site.ID, TenantID: site.TenantID, PersonID: employee.ID, Channel: Web, WebScope: SiteLocalWebScope, Version: 1, SiteVersion: site.Version, Consent: site.Consent, Active: true, StartsAt: time.Now().Add(-time.Minute), EndsAt: time.Now().Add(time.Hour)}
	require.NoError(t, s.DB.Create(&g).Error)
	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, true, true))
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: site.Version, Healthy: true, LocalWebScope: true, GroupIDs: []int64{7}, ReadyGrantIDs: []string{g.ID}}))
	var data Overview
	f.call(t, "site-control/overview", nil, &data)
	require.Len(t, data.Grants, 1)
	require.Equal(t, "employee-scope", data.Grants[0].AccessState)
	require.False(t, data.Grants[0].Synced)
}

func TestEmployeeWebRenewalKeepsOriginalGroups(t *testing.T) {
	s, site, in := employeeWebFixture(t)
	ctx := t.Context()
	g, err := s.SaveGrant(ctx, 1, in)
	require.NoError(t, err)
	ackReady(t, s, site.ID, []int64{7, 8, 9}, g.ID)
	in.ExpectedSiteVersion, in.GrantID, in.ExpectedVersion = g.SiteVersion, g.ID, g.Version
	in.ExpectedGroups = []int64{7, 8}
	in.SelectedGroupIDs = []int64{7, 8}
	_, err = s.SaveGrant(ctx, 1, in)
	require.ErrorIs(t, err, ErrConflict)
	in.SelectedGroupIDs = []int64{7}
	renewed, err := s.SaveGrant(ctx, 1, in)
	require.NoError(t, err)
	require.Equal(t, []int64{7}, renewed.GroupIDs)
	in.ExpectedSiteVersion, in.ExpectedVersion = renewed.SiteVersion, renewed.Version
	in.WebScope = SiteLocalWebScope
	_, err = s.SaveGrant(ctx, 1, in)
	require.ErrorIs(t, err, ErrInvalid)
	in.WebScope = ""
	in.UpdateScope = true
	in.SelectedGroupIDs = []int64{7, 8}
	updated, err := s.SaveGrant(ctx, 1, in)
	require.NoError(t, err)
	require.Equal(t, []int64{7, 8}, updated.GroupIDs)
}

func TestEmployeeWebSelectionIsSeparateFromFullPreview(t *testing.T) {
	s, site, in := employeeWebFixture(t)
	ctx := t.Context()
	ackReady(t, s, site.ID, []int64{7, 8, 9})
	in.ExpectedGroups = []int64{7, 8}
	_, batchErr := s.SaveCustomerGrants(ctx, 1, CustomerGrantInput{
		TenantID: site.TenantID, SiteID: site.ID, Channel: Web, ExpectedPeople: []string{in.PersonID},
		ExpectedGroups: in.ExpectedGroups, SelectedGroupIDs: []int64{7}, ExpectedSiteVersion: site.Version,
		StartsAt: in.StartsAt, EndsAt: in.EndsAt,
	})
	require.ErrorIs(t, batchErr, ErrInvalid)
	in.SelectedGroupIDs = nil
	_, err := s.SaveGrant(ctx, 1, in)
	require.ErrorIs(t, err, ErrInvalid, "a full preview cannot substitute for a selection")
	other := newSite(t, s, strings.Repeat("c", 64), strings.Repeat("d", 64))
	ackReady(t, s, other.ID, []int64{7, 8, 9})
	cross := in
	cross.SiteID, cross.ExpectedSiteVersion = other.ID, other.Version
	cross.SelectedGroupIDs = []int64{7}
	_, err = s.SaveGrant(ctx, 1, cross)
	require.ErrorIs(t, err, ErrDenied)
	for _, selection := range [][]int64{{}, {7, 7}, {9}, {8, 9}, {0}, {-1}} {
		in.SelectedGroupIDs = selection
		_, err = s.SaveGrant(ctx, 1, in)
		require.Error(t, err)
	}
	in.SelectedGroupIDs = []int64{7}
	ackReady(t, s, site.ID, []int64{7, 9})
	_, err = s.SaveGrant(ctx, 1, in)
	require.ErrorIs(t, err, ErrConflict, "even a change outside the selection invalidates the preview")
	ackReady(t, s, site.ID, []int64{7, 8, 9})
	in.ExpectedSiteVersion++
	_, err = s.SaveGrant(ctx, 1, in)
	require.ErrorIs(t, err, ErrConflict)
	in.ExpectedSiteVersion--
	g, err := s.SaveGrant(ctx, 1, in)
	require.NoError(t, err)
	require.Equal(t, []int64{7}, g.GroupIDs)
	in.GrantID, in.ExpectedVersion, in.ExpectedSiteVersion = g.ID, g.Version, g.SiteVersion
	in.UpdateScope = true
	in.SelectedGroupIDs = []int64{8, 7}
	full, err := s.SaveGrant(ctx, 1, in)
	require.NoError(t, err)
	require.Equal(t, []int64{7, 8}, full.GroupIDs)
	in.ExpectedVersion, in.ExpectedSiteVersion = full.Version, full.SiteVersion
	in.SelectedGroupIDs = []int64{8}
	narrow, err := s.SaveGrant(ctx, 1, in)
	require.NoError(t, err)
	require.Equal(t, []int64{8}, narrow.GroupIDs)
	require.NoError(t, s.Revoke(ctx, 1, g.ID))
	in.ExpectedSiteVersion, in.ExpectedVersion = narrow.SiteVersion+1, narrow.Version+1
	in.UpdateScope, in.Restore = false, true
	in.SelectedGroupIDs = []int64{7, 8}
	_, err = s.SaveGrant(ctx, 1, in)
	require.ErrorIs(t, err, ErrConflict)
	in.SelectedGroupIDs = []int64{8}
	restored, err := s.SaveGrant(ctx, 1, in)
	require.NoError(t, err)
	require.Equal(t, []int64{8}, restored.GroupIDs)
}
