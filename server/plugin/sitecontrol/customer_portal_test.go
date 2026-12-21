package sitecontrol

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/stretchr/testify/require"
)

func TestCustomerPortalKeepsPublicAPIPrefixBehindPreviewProxy(t *testing.T) {
	prior := global.GVA_CONFIG.Identity
	t.Cleanup(func() { global.GVA_CONFIG.Identity = prior })
	global.GVA_CONFIG.Identity.Issuer = testIssuer
	global.GVA_CONFIG.Identity.RedirectURL = "https://gva.example/api/admin/auth/callback"
	t.Setenv("GVA_IDENTITY_HTTP_PROXY", "")
	file := filepath.Join(t.TempDir(), "portal.json")
	require.NoError(t, os.WriteFile(file, []byte(`{"clientId":"portal-test","clientSecret":"fixture","requiredACR":"mfa"}`), 0600))
	portal, err := loadCustomerPortal(file, "/site-control/customer")
	require.NoError(t, err)
	require.Equal(t, "/api/site-control/customer", portal.path)
	require.Equal(t, "/site-control/customer", portal.routePath)
	require.Equal(t, "https://gva.example", portal.origin)
	require.Equal(t, portal.origin, WechatOrigin())

	t.Setenv("GVA_SITE_CUSTOMER_ORIGIN", "https://portal.example")
	t.Setenv("GVA_SITE_WECHAT_ORIGIN", "https://wx.example")
	portal, err = loadCustomerPortal(file, "/site-control/customer")
	require.NoError(t, err)
	require.Equal(t, "https://portal.example/api/site-control/customer", portal.origin+portal.path)
	require.Equal(t, "https://wx.example", WechatOrigin())
	for _, invalid := range []string{"http://a.example", "https://a.example/path", "https://user@a.example", "https://a.example?x=1", "https://a.example:99999"} {
		t.Setenv("GVA_SITE_CUSTOMER_ORIGIN", invalid)
		t.Setenv("GVA_SITE_WECHAT_ORIGIN", invalid)
		_, err = loadCustomerPortal(file, "/site-control/customer")
		require.ErrorIs(t, err, ErrInvalid)
		require.Empty(t, WechatOrigin())
	}
}

func TestCustomerGrantLaunchAndRevocationThroughGateway(t *testing.T) {
	ctx := context.Background()
	s := openService(t)
	s.Issuer = testIssuer
	input, directory, site := newEmployeeOpening(t, s)
	other := newSite(t, s, strings.Repeat("c", 64), strings.Repeat("d", 64))
	_, err := s.OpenEmployee(ctx, 1, input, directory)
	require.NoError(t, err)
	person, err := personByID(s.DB, input.ID)
	require.NoError(t, err)
	now := time.Now()
	session := customerSiteSession{Digest: strings.Repeat("a", 64), PersonID: person.ID, ExpiresAt: now.Add(time.Hour)}
	require.NoError(t, s.DB.Create(&session).Error)
	actor := Actor{SessionID: session.Digest, Issuer: person.Issuer, Subject: person.Subject}
	ackReady(t, s, site.ID, []int64{9})
	_, err = s.StartLaunch(ctx, actor, site.ID)
	require.ErrorIs(t, err, ErrDenied)

	batch := CustomerGrantInput{TenantID: site.TenantID, SiteID: other.ID, Channel: Web,
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour)}
	_, err = s.SaveCustomerGrants(ctx, 1, batch)
	require.ErrorIs(t, err, ErrDenied)
	batch.SiteID = site.ID
	result, err := s.SaveCustomerGrants(ctx, 1, batch)
	require.NoError(t, err)
	require.Equal(t, customerGrantResult{Saved: 1}, result)
	result, err = s.SaveCustomerGrants(ctx, 1, batch)
	require.NoError(t, err)
	require.Equal(t, customerGrantResult{Skipped: 1}, result)
	var grant Grant
	require.NoError(t, s.DB.First(&grant, "site_id = ? AND person_id = ? AND channel = ?", site.ID, person.ID, Web).Error)
	_, err = s.StartLaunch(ctx, actor, site.ID)
	require.ErrorIs(t, err, ErrUnavailable)
	ackReady(t, s, site.ID, []int64{9}, grant.ID)
	items, err := s.ChannelSites(ctx, person.ID, Web)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "ready", items[0].State)
	require.NoError(t, s.DB.Model(&grant).Update("starts_at", now.Add(time.Minute)).Error)
	items, err = s.ChannelSites(ctx, person.ID, Web)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "scheduled", items[0].State)
	_, err = s.StartLaunch(ctx, actor, site.ID)
	require.ErrorIs(t, err, ErrDenied)
	require.NoError(t, s.DB.Model(&grant).Update("starts_at", batch.StartsAt).Error)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: grant.SiteVersion, Healthy: true, GroupIDs: []int64{9}, FailedPersonIDs: []string{person.ID}}))
	items, err = s.ChannelSites(ctx, person.ID, Web)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "mapping-error", items[0].State)
	ackReady(t, s, site.ID, []int64{9}, grant.ID)
	launch, err := s.StartLaunch(ctx, actor, site.ID)
	require.NoError(t, err)
	location, err := url.Parse(launch.URL)
	require.NoError(t, err)
	require.Equal(t, "/access/start", location.Path)
	consume := ConsumeInput{Launch: location.Query().Get("launch"), SiteID: site.ID, Issuer: actor.Issuer, Subject: "other"}
	_, err = s.Consume(ctx, site.ID, consume)
	require.ErrorIs(t, err, ErrDenied)
	consume.Subject = actor.Subject
	decision, err := s.Consume(ctx, site.ID, consume)
	require.NoError(t, err)
	require.NoError(t, s.Check(ctx, site.ID, decision))
	require.ErrorIs(t, s.Check(ctx, other.ID, decision), ErrDenied)

	// Editing and deleting invalidate the earlier gateway receipt.
	_, err = s.SaveGrant(ctx, 1, GrantInput{GrantID: grant.ID, ExpectedVersion: grant.Version, PersonID: person.ID,
		SiteID: site.ID, Channel: Web, StartsAt: batch.StartsAt, EndsAt: now.Add(2 * time.Hour)})
	require.NoError(t, err)
	require.ErrorIs(t, s.Check(ctx, site.ID, decision), ErrDenied)
	require.NoError(t, s.Revoke(ctx, 1, grant.ID))
	_, err = s.StartLaunch(ctx, actor, site.ID)
	require.ErrorIs(t, err, ErrDenied)
}

func TestCustomerBatchUsesGroupsAndSkipsRevokedWebGrants(t *testing.T) {
	ctx := t.Context()
	s := openService(t)
	s.Issuer = testIssuer
	input, directory, site := newEmployeeOpening(t, s)
	_, err := s.OpenEmployee(ctx, 1, input, directory)
	require.NoError(t, err)
	now := time.Now()
	batch := CustomerGrantInput{TenantID: site.TenantID, SiteID: site.ID, Channel: Web,
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour)}
	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, true, true))
	var previousID string
	for i := 0; i < 2; i++ {
		snapshot, err := s.Snapshot(ctx, site.ID)
		require.NoError(t, err)
		require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: snapshot.Version, Healthy: true, LocalWebScope: true, GroupIDs: []int64{1}}))
		batch.ExpectedSiteVersion, batch.ExpectedGroups = snapshot.Version, []int64{1}
		batch.ExpectedPeople = nil
		if i == 0 {
			batch.ExpectedPeople = []string{"changed-preview"}
			_, err = s.SaveCustomerGrants(ctx, 1, batch)
			require.ErrorIs(t, err, ErrConflict)
			batch.ExpectedPeople = []string{input.ID}
		}
		result, err := s.SaveCustomerGrants(ctx, 1, batch)
		require.NoError(t, err)
		if i == 0 {
			require.Equal(t, customerGrantResult{Saved: 1}, result)
		} else {
			require.Equal(t, customerGrantResult{Skipped: 1}, result)
		}
		var grant Grant
		require.NoError(t, s.DB.First(&grant, "site_id = ? AND person_id = ? AND channel = ?", site.ID, input.ID, Web).Error)
		require.Empty(t, grant.WebScope)
		require.Equal(t, []int64{1}, grant.GroupIDs)
		require.Equal(t, i == 0, grant.Active)
		if i == 0 {
			previousID = grant.ID
			require.NoError(t, s.Revoke(ctx, 1, grant.ID))
		} else {
			require.Equal(t, previousID, grant.ID)
		}
	}
}

func TestEmployeeWebScopeWithLocalCapableSite(t *testing.T) {
	ctx := t.Context()
	s := openService(t)
	s.Issuer = testIssuer
	input, directory, site := newEmployeeOpening(t, s)
	_, err := s.OpenEmployee(ctx, 1, input, directory)
	require.NoError(t, err)
	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, true, true))
	snap, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: snap.Version, Healthy: true, LocalWebScope: true, GroupIDs: []int64{1}}))
	req := GrantInput{PersonID: input.ID, SiteID: site.ID, Channel: Web, ExpectedSiteVersion: snap.Version,
		StartsAt: time.Now().Add(-time.Minute), EndsAt: time.Now().Add(time.Hour), ExpectedGroups: []int64{1}}
	stale := req
	stale.ExpectedGroups, stale.WebScope = nil, SiteLocalWebScope
	_, err = s.SaveGrant(ctx, 1, stale)
	require.ErrorIs(t, err, ErrInvalid)
	grant, err := s.SaveGrant(ctx, 1, req)
	require.NoError(t, err)
	snap, err = s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Len(t, snap.Grants, 1)
	require.Empty(t, snap.Grants[0].WebScope)
	require.Equal(t, []int64{1}, snap.Grants[0].GroupIDs)

	// Simulate an earlier employee grant sent with the engineer-only scope.
	require.NoError(t, s.DB.Model(&grant).Updates(map[string]any{"web_scope": SiteLocalWebScope, "group_ids": "[]"}).Error)
	req.GrantID, req.ExpectedVersion, req.ExpectedSiteVersion = grant.ID, grant.Version, snap.Version
	_, err = s.SaveGrant(ctx, 1, req)
	require.ErrorIs(t, err, ErrConflict)
	req.UpdateScope = true
	require.NoError(t, s.DB.Model(&site).Update("scope_review_required", true).Error)
	_, err = s.SaveGrant(ctx, 1, req)
	require.ErrorIs(t, err, ErrDenied)
	require.NoError(t, s.DB.Model(&site).Update("scope_review_required", false).Error)
	req.ExpectedGroups = []int64{2}
	_, err = s.SaveGrant(ctx, 1, req)
	require.ErrorIs(t, err, ErrConflict)
	req.ExpectedGroups = []int64{1}
	fixed, err := s.SaveGrant(ctx, 1, req)
	require.NoError(t, err)
	require.Empty(t, fixed.WebScope)
	require.Equal(t, []int64{1}, fixed.GroupIDs)
	require.Equal(t, grant.Version+1, fixed.Version)
	require.Equal(t, snap.Version+1, fixed.SiteVersion)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: fixed.SiteVersion, Healthy: true, LocalWebScope: true, GroupIDs: []int64{1}, ReadyGrantIDs: []string{fixed.ID}}))
	items, err := s.ChannelSites(ctx, input.ID, Web)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "ready", items[0].State)
}
