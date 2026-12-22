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
	require.NoError(t, s.DB.Model(&site).Update("approved_group_ids", "[9]").Error)
	ackReady(t, s, site.ID, []int64{9})
	_, err = s.StartLaunch(ctx, actor, site.ID)
	require.ErrorIs(t, err, ErrDenied)

	batch := CustomerGrantInput{TenantID: site.TenantID, SiteID: other.ID, Channel: Web,
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour)}
	_, err = s.SaveCustomerGrants(ctx, 1, batch)
	require.ErrorIs(t, err, ErrDenied)
	batch.SiteID = site.ID
	snap, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	batch.ExpectedSiteVersion, batch.ExpectedGroups, batch.ExpectedPeople = snap.Version, []int64{9}, []string{input.ID}
	result, err := s.SaveCustomerGrants(ctx, 1, batch)
	require.NoError(t, err)
	require.Equal(t, customerGrantResult{Saved: 1}, result)
	batch.ExpectedSiteVersion++
	batch.ExpectedPeople = nil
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
	_, err = s.SaveGrant(ctx, 1, GrantInput{GrantID: grant.ID, ExpectedVersion: grant.Version, ExpectedSiteVersion: grant.SiteVersion, ExpectedGroups: []int64{9}, SelectedGroupIDs: []int64{9}, PersonID: person.ID,
		SiteID: site.ID, Channel: Web, StartsAt: batch.StartsAt, EndsAt: now.Add(2 * time.Hour)})
	require.NoError(t, err)
	require.ErrorIs(t, s.Check(ctx, site.ID, decision), ErrDenied)
	require.NoError(t, s.Revoke(ctx, 1, grant.ID))
	_, err = s.StartLaunch(ctx, actor, site.ID)
	require.ErrorIs(t, err, ErrDenied)
}

func TestCustomerBatchSkipsRevokedEmployeeWebScope(t *testing.T) {
	ctx := t.Context()
	s := openService(t)
	s.Issuer = testIssuer
	input, directory, site := newEmployeeOpening(t, s)
	_, err := s.OpenEmployee(ctx, 1, input, directory)
	require.NoError(t, err)
	now := time.Now()
	batch := CustomerGrantInput{TenantID: site.TenantID, SiteID: site.ID, Channel: Web,
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour)}
	require.NoError(t, s.DB.Model(&site).Update("approved_group_ids", "[9]").Error)
	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, true, true))
	var previousID string
	for i := 0; i < 2; i++ {
		snapshot, err := s.Snapshot(ctx, site.ID)
		require.NoError(t, err)
		require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: snapshot.Version, Healthy: true, LocalWebScope: true, GroupIDs: []int64{9, 10}}))
		batch.ExpectedSiteVersion, batch.WebScope = snapshot.Version, SiteLocalWebScope
		batch.ExpectedPeople = []string{input.ID}
		_, err = s.SaveCustomerGrants(ctx, 1, batch)
		require.ErrorIs(t, err, ErrInvalid)
		batch.WebScope, batch.ExpectedGroups = "", []int64{9}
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
		require.Equal(t, []int64{9}, grant.GroupIDs)
		require.Equal(t, i == 0, grant.Active)
		if i == 0 {
			previousID = grant.ID
			require.NoError(t, s.Revoke(ctx, 1, grant.ID))
		} else {
			require.Equal(t, previousID, grant.ID)
		}
	}
}
