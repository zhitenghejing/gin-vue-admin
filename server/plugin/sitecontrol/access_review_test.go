package sitecontrol

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPortalFormPolicyAndOrigin(t *testing.T) {
	p := &customerPortal{origin: "https://example.test", path: "/portal", routePath: "/portal"}
	app := gin.New()
	API{portal: p}.registerCustomerPortal(app)
	call := func(method, path, origin string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Origin", origin)
		app.ServeHTTP(rec, r)
		return rec
	}
	require.Equal(t, "same-origin", call("GET", p.path, "").Header().Get("Referrer-Policy"))
	for _, action := range []string{"/launch", "/logout"} {
		for _, bad := range []string{"", "null", "https://other.test"} {
			require.Equal(t, http.StatusForbidden, call("POST", p.path+action, bad).Code)
		}
		require.Equal(t, http.StatusSeeOther, call("POST", p.path+action, p.origin).Code)
	}
}

func TestGrantRestoreAndChangeGuards(t *testing.T) {
	ctx := t.Context()
	s := openService(t)
	s.Issuer = testIssuer
	employee, directory, site := newEmployeeOpening(t, s)
	_, err := s.OpenEmployee(ctx, 1, employee, directory)
	require.NoError(t, err)
	current := func() Site { v, err := siteByID(s.DB, site.ID); require.NoError(t, err); return v }
	read := func() Grant { var g Grant; require.NoError(t, s.DB.First(&g, "site_id = ?", site.ID).Error); return g }
	channels := func(version uint64, enabled, confirm bool) error {
		return s.DB.Transaction(func(tx *gorm.DB) error { return UpdateChannels(tx, 1, site.ID, version, enabled, nil, confirm) })
	}
	require.NoError(t, channels(current().Version, true, false))
	ackReady(t, s, site.ID, []int64{1, 2})
	in := GrantInput{SiteID: site.ID, PersonID: employee.ID, Channel: Mobile, StartsAt: time.Now().Add(-time.Hour), EndsAt: time.Now().Add(time.Hour), ExpectedSiteVersion: current().Version, ExpectedGroups: []int64{1}}
	_, err = s.SaveGrant(ctx, 1, in)
	require.ErrorIs(t, err, ErrConflict)
	in.ExpectedGroups = []int64{1, 2}
	grant, err := s.SaveGrant(ctx, 1, in)
	require.NoError(t, err)
	require.ErrorIs(t, channels(in.ExpectedSiteVersion, false, true), ErrConflict)
	require.ErrorIs(t, channels(current().Version, false, false), ErrConflict)
	// A failed template write must roll back both the channel and revocations.
	ver := current().Version
	abort := errors.New("template write failed")
	require.ErrorIs(t, s.DB.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, UpdateChannels(tx, 1, site.ID, ver, false, nil, true))
		return abort
	}), abort)
	require.True(t, current().MobileEnabled && read().Active)
	require.NoError(t, channels(ver, false, true))
	require.NoError(t, channels(current().Version, true, false))
	r := read()
	require.False(t, r.Active)
	in.ExpectedSiteVersion = current().Version
	in.GrantID = r.ID
	in.ExpectedVersion = r.Version
	_, err = s.SaveGrant(ctx, 1, in)
	require.ErrorIs(t, err, ErrConflict)
	batch := CustomerGrantInput{SiteID: site.ID, TenantID: site.TenantID, Channel: Mobile, StartsAt: in.StartsAt, EndsAt: in.EndsAt}
	result, err := s.SaveCustomerGrants(ctx, 1, batch)
	require.NoError(t, err)
	require.Equal(t, 1, result.Skipped)
	require.False(t, read().Active)
	in.Restore = true
	_, err = s.SaveGrant(ctx, 1, in)
	require.NoError(t, err)
	require.ErrorIs(t, s.revokeVersion(ctx, 1, grant.ID, grant.Version), ErrConflict)
	require.True(t, read().Active)
	edit := SiteInput{ID: site.ID, TenantID: site.TenantID, Name: site.Name, RemoteOrigin: site.RemoteOrigin, Consent: site.Consent + " changed", AgentFingerprint: site.AgentFingerprint, GatewayFingerprint: site.GatewayFingerprint, ExpectedVersion: current().Version, MobileEnabled: true, NotifyEnabled: site.NotifyEnabled}
	_, err = s.SaveSite(ctx, 1, edit)
	require.ErrorIs(t, err, ErrConflict)
	require.True(t, read().Active)
	edit.ConfirmRevocation = true
	saved, err := s.SaveSite(ctx, 1, edit)
	require.NoError(t, err)
	require.False(t, read().Active)
	_, err = s.SaveSite(ctx, 1, edit)
	require.ErrorIs(t, err, ErrConflict)
	edit.ExpectedVersion = saved.Version
	same, err := s.SaveSite(ctx, 1, edit)
	require.NoError(t, err)
	require.Equal(t, saved.Version, same.Version)
}

func TestAccessScopeReviewAfterReplacement(t *testing.T) {
	f := automaticAPI(t)
	site := f.add(t)
	f.pair(t, site)
	g := f.grant(t, site)
	f.pair(t, site)
	s := f.api.service
	ctx := t.Context()
	ackReady(t, s, site.ID, []int64{7, 8})
	current := f.current(t)
	require.True(t, current.ScopeReviewRequired)
	require.Equal(t, []int64{7}, current.ApprovedGroupIDs)
	require.Empty(t, allowedGroups(current))
	var prior Grant
	require.NoError(t, s.DB.First(&prior, "id = ?", g.ID).Error)
	input := GrantInput{GrantID: g.ID, ExpectedVersion: prior.Version, PersonID: g.PersonID, SiteID: g.SiteID, Channel: g.Channel, StartsAt: g.StartsAt, EndsAt: g.EndsAt, Restore: true}
	_, err := s.SaveGrant(ctx, 1, input)
	require.ErrorIs(t, err, ErrDenied)
	saved, err := s.SaveSite(ctx, 1, SiteInput{ID: site.ID, TenantID: site.TenantID, AutoConnect: true, Name: site.Name, Consent: site.Consent, ApprovedGroupIDs: []int64{7}, ExpectedVersion: current.Version, ConfirmScope: true})
	require.NoError(t, err)
	require.False(t, saved.ScopeReviewRequired)
	restored, err := s.SaveGrant(ctx, 1, input)
	require.NoError(t, err)
	require.Equal(t, []int64{7}, restored.GroupIDs)
}
