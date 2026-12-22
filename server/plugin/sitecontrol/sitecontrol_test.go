package sitecontrol

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const testIssuer = "https://identity.invalid/realms/gva"

func openService(t *testing.T) Service {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	service := Service{DB: db}
	require.NoError(t, service.Migrate())
	require.NoError(t, db.AutoMigrate(&identity.SysUser{}, &identity.AuthSession{}, &identity.IdentityAccount{}, &identity.ConsoleAdmission{}))
	return service
}

func newSite(t *testing.T, s Service, agent, gateway string) Site {
	t.Helper()
	ctx := context.Background()
	tenant, err := s.SaveTenant(ctx, 1, Tenant{Name: "A customer"})
	require.NoError(t, err)
	site, err := s.SaveSite(ctx, 1, SiteInput{TenantID: tenant.ID, Name: "Night",
		RemoteOrigin: "https://" + uuid.NewString() + ".invalid", Consent: "approved", AgentFingerprint: agent, GatewayFingerprint: gateway, MobileEnabled: true, NotifyEnabled: true})
	require.NoError(t, err)
	return site
}

func newEngineer(t *testing.T, s Service) (Person, Actor) {
	t.Helper()
	ctx := context.Background()
	user := identity.SysUser{GVA_MODEL: global.GVA_MODEL{ID: 2}, Username: "engineer", Enable: 1, AuthorityId: 888}
	require.NoError(t, s.DB.Create(&user).Error)
	require.NoError(t, s.DB.Create(&identity.SysAuthority{AuthorityId: user.AuthorityId, AuthorityName: "Company user"}).Error)
	require.NoError(t, s.DB.Create(&identity.SysUserAuthority{SysUserId: user.ID, SysAuthorityAuthorityId: user.AuthorityId}).Error)
	account := identity.IdentityAccount{Issuer: testIssuer, Subject: "remote-subject", AdminUserID: user.ID}
	require.NoError(t, s.DB.Create(&account).Error)
	require.NoError(t, s.DB.Create(&identity.ConsoleAdmission{IdentityAccountID: account.ID, Active: true}).Error)
	session := identity.AuthSession{ID: "local-session", Kind: "admin", IdentityAccountID: account.ID,
		UserID: user.ID, AuthorityID: user.AuthorityId, ExpiresAt: time.Now().Add(time.Hour)}
	require.NoError(t, s.DB.Create(&session).Error)
	person, err := s.SavePerson(ctx, 1, Person{Name: "Named engineer", Issuer: account.Issuer, Subject: account.Subject,
		Kind: Engineer, Active: true, AdminUserID: &user.ID})
	require.NoError(t, err)
	actor, err := s.Actor(ctx, user.ID, session.ID)
	require.NoError(t, err)
	return person, actor
}

func ackReady(t *testing.T, s Service, siteID string, groups []int64, grantIDs ...string) {
	t.Helper()
	ctx := context.Background()
	snapshot, err := s.Snapshot(ctx, siteID)
	require.NoError(t, err)
	require.NoError(t, s.Acknowledge(ctx, siteID, Ack{
		Version: snapshot.Version, GroupIDs: groups, Healthy: true, ReadyGrantIDs: grantIDs,
	}))
	site, err := siteByID(s.DB, siteID)
	require.NoError(t, err)
	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, true, false))
}

func TestEmployeeRosterHasOnlyOnePrimarySitePerTenant(t *testing.T) {
	s := openService(t)
	site := newSite(t, s, strings.Repeat("a", 64), strings.Repeat("b", 64))
	_, err := s.SaveSite(context.Background(), 1, SiteInput{TenantID: site.TenantID, Name: "Duplicate site",
		RemoteOrigin: "https://duplicate.invalid", Consent: "approved",
		AgentFingerprint: strings.Repeat("c", 64), GatewayFingerprint: strings.Repeat("d", 64)})
	require.ErrorIs(t, err, ErrConflict)
}

func TestLaunchBoundToIdentitySiteAndGrant(t *testing.T) {
	s := openService(t)
	ctx := context.Background()
	site := newSite(t, s, strings.Repeat("a", 64), strings.Repeat("b", 64))
	other := newSite(t, s, strings.Repeat("c", 64), strings.Repeat("d", 64))
	person, actor := newEngineer(t, s)
	now := time.Now().UTC()
	input := GrantInput{PersonID: person.ID, SiteID: site.ID, Channel: Web, StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour)}
	_, err := s.SaveGrant(ctx, 1, input)
	require.ErrorIs(t, err, ErrDenied)

	err = s.SaveCustomerAssignments(ctx, 1, CustomerAssignmentsInput{
		TenantID: site.TenantID, AdminUserIDs: []uint{actor.ID}, ExpectedAdminUserIDs: []uint{},
	})
	require.NoError(t, err)
	ackReady(t, s, site.ID, []int64{7, 8})
	_, err = s.SaveGrant(ctx, actor.ID, input)
	require.ErrorIs(t, err, ErrDenied)
	require.Contains(t, errBrief(err), "其他管理员")
	grant, err := s.SaveGrant(ctx, 1, input)
	require.NoError(t, err)
	list, err := s.MySites(ctx, actor)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "syncing", list[0].State)
	_, err = s.StartLaunch(ctx, actor, site.ID)
	require.ErrorIs(t, err, ErrUnavailable)

	ackReady(t, s, site.ID, []int64{7, 8, 99}, grant.ID)
	snapshot, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Equal(t, []int64{7, 8}, snapshot.Grants[0].GroupIDs)
	otherSnapshot, err := s.Snapshot(ctx, other.ID)
	require.NoError(t, err)
	require.Empty(t, otherSnapshot.People)
	require.Empty(t, otherSnapshot.Grants)
	require.ErrorIs(t, s.Acknowledge(ctx, other.ID, Ack{Version: other.Version, Healthy: true, ReadyGrantIDs: []string{grant.ID}}), ErrInvalid)

	launch, err := s.StartLaunch(ctx, actor, site.ID)
	require.NoError(t, err)
	location, err := url.Parse(launch.URL)
	require.NoError(t, err)
	require.Equal(t, site.RemoteOrigin, location.Scheme+"://"+location.Host)
	secret := location.Query().Get("launch")
	require.Len(t, secret, 43)
	consume := ConsumeInput{SiteID: site.ID, Launch: secret, Issuer: actor.Issuer, Subject: "other"}
	_, err = s.Consume(ctx, site.ID, consume)
	require.ErrorIs(t, err, ErrDenied)
	consume.Subject = actor.Subject
	_, err = s.Consume(ctx, other.ID, consume)
	require.ErrorIs(t, err, ErrDenied)
	decision, err := s.Consume(ctx, site.ID, consume)
	require.NoError(t, err)
	require.Equal(t, launch.RequestID, decision.RequestID)
	require.Equal(t, grant.Version, decision.GrantVersion)
	_, err = s.Consume(ctx, site.ID, consume)
	require.ErrorIs(t, err, ErrDenied)
	require.NoError(t, s.Check(ctx, site.ID, decision))
	var role identity.SysUserAuthority
	require.NoError(t, s.DB.First(&role, "sys_user_id = ?", actor.ID).Error)
	require.NoError(t, s.DB.Where("sys_user_id = ?", actor.ID).Delete(&identity.SysUserAuthority{}).Error)
	require.ErrorIs(t, s.Check(ctx, site.ID, decision), ErrDenied)
	require.NoError(t, s.DB.Create(&role).Error)
	require.NoError(t, s.DB.Model(&identity.ConsoleAdmission{}).Where("active = ?", true).Update("active", false).Error)
	require.ErrorIs(t, s.Check(ctx, site.ID, decision), ErrDenied)
	require.NoError(t, s.DB.Model(&identity.ConsoleAdmission{}).Where("active = ?", false).Update("active", true).Error)
	invalidReceipt := decision
	invalidReceipt.RequestID = uuid.NewString()
	require.ErrorIs(t, s.Check(ctx, site.ID, invalidReceipt), ErrDenied)
	require.NoError(t, s.DB.Model(&identity.AuthSession{}).Where("id = ?", actor.SessionID).Update("revoked_at", time.Now()).Error)
	require.ErrorIs(t, s.Check(ctx, site.ID, decision), ErrDenied)
	require.NoError(t, s.DB.Model(&identity.AuthSession{}).Where("id = ?", actor.SessionID).Update("revoked_at", nil).Error)

	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, false, false))
	require.ErrorIs(t, s.Check(ctx, site.ID, decision), ErrUnavailable)
	ackReady(t, s, site.ID, []int64{7, 8, 99}, grant.ID)

	input.Channel = Mobile
	mobile, err := s.SaveGrant(ctx, 1, input)
	require.NoError(t, err)
	ackReady(t, s, site.ID, []int64{7, 8, 99}, grant.ID, mobile.ID)
	require.NoError(t, s.Revoke(ctx, 1, grant.ID))
	require.ErrorIs(t, s.Check(ctx, site.ID, decision), ErrDenied)
	_, _, err = s.ChannelSite(ctx, person.ID, site.ID, Mobile)
	require.NoError(t, err)
	current, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: current.Version, GroupIDs: []int64{7, 8, 99}, ReadyGrantIDs: []string{mobile.ID}}))
	mobileSites, err := s.ChannelSites(ctx, person.ID, Mobile)
	require.NoError(t, err)
	require.Len(t, mobileSites, 1)
	require.Equal(t, "offline", mobileSites[0].State)
	_, _, err = s.ChannelSite(ctx, person.ID, site.ID, Mobile)
	require.ErrorIs(t, err, ErrUnavailable)
}

func TestRenewalPreservesScopeAndRecordsImmutableHistory(t *testing.T) {
	s := openService(t)
	ctx := context.Background()
	site := newSite(t, s, strings.Repeat("a", 64), strings.Repeat("b", 64))
	person, actor := newEngineer(t, s)
	err := s.SaveCustomerAssignments(ctx, 1, CustomerAssignmentsInput{
		TenantID: site.TenantID, AdminUserIDs: []uint{actor.ID}, ExpectedAdminUserIDs: []uint{},
	})
	require.NoError(t, err)
	ackReady(t, s, site.ID, []int64{7})
	input := GrantInput{PersonID: person.ID, SiteID: site.ID, Channel: Web,
		StartsAt: time.Now().Add(-time.Minute), EndsAt: time.Now().Add(time.Hour)}
	grant, err := s.SaveGrant(ctx, 1, input)
	require.NoError(t, err)
	ackReady(t, s, site.ID, []int64{7, 8}, grant.ID)
	_, err = s.SaveGrant(ctx, 1, input)
	require.ErrorIs(t, err, ErrConflict)
	input.GrantID, input.ExpectedVersion = grant.ID, grant.Version
	input.EndsAt = input.EndsAt.Add(time.Hour)
	renewed, err := s.SaveGrant(ctx, 1, input)
	require.NoError(t, err)
	require.Equal(t, []int64{7}, renewed.GroupIDs)
	_, err = s.SaveGrant(ctx, 1, input)
	require.ErrorIs(t, err, ErrConflict)
	input.ExpectedVersion, input.UpdateScope = renewed.Version, true
	expanded, err := s.SaveGrant(ctx, 1, input)
	require.NoError(t, err)
	require.Equal(t, []int64{7, 8}, expanded.GroupIDs)
	err = s.SaveCustomerAssignments(ctx, 1, CustomerAssignmentsInput{
		TenantID: site.TenantID, AdminUserIDs: []uint{}, ExpectedAdminUserIDs: []uint{actor.ID},
	})
	require.NoError(t, err)
	history, total, err := s.GrantHistory(ctx, grant.ID, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 4, total)
	require.False(t, history[0].Active)
	require.Equal(t, []int64{7, 8}, history[1].GroupIDs)
	require.Equal(t, []int64{7}, history[3].GroupIDs)
	require.True(t, history[3].EndsAt.Before(history[2].EndsAt))
}

func TestSiteLocalWebGrantRequiresGatewayAndGrantAcknowledgements(t *testing.T) {
	s := openService(t)
	ctx := context.Background()
	site := newSite(t, s, strings.Repeat("a", 64), strings.Repeat("b", 64))
	person, actor := newEngineer(t, s)
	require.NoError(t, s.DB.Model(&identity.SysUser{}).Where("id = ?", actor.ID).Update("nick_name", "张三").Error)
	require.NoError(t, s.SaveCustomerAssignments(ctx, 1, CustomerAssignmentsInput{
		TenantID: site.TenantID, AdminUserIDs: []uint{actor.ID}, ExpectedAdminUserIDs: []uint{},
	}))
	snapshot, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Len(t, snapshot.People, 1)
	require.Equal(t, "engineer", snapshot.People[0].Username)
	require.Equal(t, "张三", snapshot.People[0].Name)
	require.Equal(t, person.Subject, snapshot.People[0].Subject)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: snapshot.Version, Healthy: true, LocalWebScope: true}))
	now := time.Now()
	input := GrantInput{PersonID: person.ID, SiteID: site.ID, Channel: Web, WebScope: SiteLocalWebScope,
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour)}
	_, err = s.SaveGrant(ctx, 1, input)
	require.ErrorIs(t, err, ErrUnavailable)
	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, true, true))
	input.SelectedGroupIDs = []int64{7}
	_, err = s.SaveGrant(ctx, 1, input)
	require.ErrorIs(t, err, ErrInvalid)
	input.SelectedGroupIDs = nil
	// The first grant defaults to site-local once both peers are ready.
	input.WebScope = ""
	grant, err := s.SaveGrant(ctx, 1, input)
	require.NoError(t, err)
	require.Equal(t, SiteLocalWebScope, grant.WebScope)
	require.Empty(t, grant.GroupIDs)
	_, err = s.StartLaunch(ctx, actor, site.ID)
	require.ErrorIs(t, err, ErrUnavailable)
	snapshot, err = s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Len(t, snapshot.Grants, 1)
	require.Equal(t, SiteLocalWebScope, snapshot.Grants[0].WebScope)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: snapshot.Version, Healthy: true, LocalWebScope: true}))
	_, err = s.StartLaunch(ctx, actor, site.ID)
	require.ErrorIs(t, err, ErrUnavailable)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: snapshot.Version, Healthy: true, LocalWebScope: true,
		FailedPersonIDs: []string{person.ID}, ReadyGrantIDs: []string{grant.ID}}))
	sites, err := s.MySites(ctx, actor)
	require.NoError(t, err)
	require.Len(t, sites, 1)
	require.Equal(t, "mapping-error", sites[0].State)
	_, err = s.StartLaunch(ctx, actor, site.ID)
	require.ErrorIs(t, err, ErrUnavailable)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: snapshot.Version, Healthy: true, LocalWebScope: true, ReadyGrantIDs: []string{grant.ID}}))
	launch, err := s.StartLaunch(ctx, actor, site.ID)
	require.NoError(t, err)
	target, err := url.Parse(launch.URL)
	require.NoError(t, err)
	decision, err := s.Consume(ctx, site.ID, ConsumeInput{SiteID: site.ID, Launch: target.Query().Get("launch"),
		Issuer: actor.Issuer, Subject: actor.Subject})
	require.NoError(t, err)
	require.Equal(t, SiteLocalWebScope, decision.WebScope)
	require.NoError(t, s.Check(ctx, site.ID, decision))
	_, err = s.SaveSite(ctx, 1, SiteInput{ID: site.ID, TenantID: site.TenantID, Name: site.Name, RemoteOrigin: site.RemoteOrigin,
		Consent: site.Consent, AgentFingerprint: site.AgentFingerprint, GatewayFingerprint: site.GatewayFingerprint, ApprovedGroupIDs: []int64{7}})
	require.NoError(t, err)
	require.NoError(t, s.Check(ctx, site.ID, decision))
	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, true, false))
	require.ErrorIs(t, s.Check(ctx, site.ID, decision), ErrUnavailable)
	sites, err = s.MySites(ctx, actor)
	require.NoError(t, err)
	require.Len(t, sites, 1)
	require.Equal(t, "local-scope-pending", sites[0].PendingReason)
	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, true, true))
	require.NoError(t, s.Check(ctx, site.ID, decision))
	require.NoError(t, s.Revoke(ctx, 1, grant.ID))
	require.ErrorIs(t, s.Check(ctx, site.ID, decision), ErrDenied)
}

func TestLegacyWebGrantKeepsItsGroupsUntilExplicitConversion(t *testing.T) {
	s := openService(t)
	ctx := context.Background()
	site := newSite(t, s, strings.Repeat("a", 64), strings.Repeat("b", 64))
	person, actor := newEngineer(t, s)
	require.NoError(t, s.SaveCustomerAssignments(ctx, 1, CustomerAssignmentsInput{
		TenantID: site.TenantID, AdminUserIDs: []uint{actor.ID}, ExpectedAdminUserIDs: []uint{},
	}))
	ackReady(t, s, site.ID, []int64{7})
	input := GrantInput{PersonID: person.ID, SiteID: site.ID, Channel: Web,
		StartsAt: time.Now().Add(-time.Minute), EndsAt: time.Now().Add(time.Hour)}
	original, err := s.SaveGrant(ctx, 1, input)
	require.NoError(t, err)
	require.Empty(t, original.WebScope)
	snapshot, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: snapshot.Version, GroupIDs: []int64{7, 8}, Healthy: true,
		LocalWebScope: true, ReadyGrantIDs: []string{original.ID}}))
	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, true, true))
	input.GrantID, input.ExpectedVersion = original.ID, original.Version
	renewed, err := s.SaveGrant(ctx, 1, input)
	require.NoError(t, err)
	require.Empty(t, renewed.WebScope)
	require.Equal(t, []int64{7}, renewed.GroupIDs)
	input.ExpectedVersion, input.WebScope = renewed.Version, SiteLocalWebScope
	converted, err := s.SaveGrant(ctx, 1, input)
	require.NoError(t, err)
	require.Equal(t, SiteLocalWebScope, converted.WebScope)
	require.Empty(t, converted.GroupIDs)
	history, total, err := s.GrantHistory(ctx, original.ID, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 3, total)
	require.Equal(t, SiteLocalWebScope, history[0].WebScope)
	require.Empty(t, history[1].WebScope)
	require.Equal(t, []int64{7}, history[1].GroupIDs)

	input.GrantID, input.ExpectedVersion, input.WebScope, input.Channel = "", 0, "", Mobile
	mobile, err := s.SaveGrant(ctx, 1, input)
	require.NoError(t, err)
	require.Empty(t, mobile.WebScope)
	require.Equal(t, []int64{7, 8}, mobile.GroupIDs)
}

func TestLegacyNameCorrectionRequiresCurrentMappingFailure(t *testing.T) {
	s := openService(t)
	ctx := context.Background()
	site := newSite(t, s, strings.Repeat("a", 64), strings.Repeat("b", 64))
	person, err := s.SavePerson(ctx, 1, Person{TenantID: site.TenantID, Name: "Customer", Kind: Employee,
		Issuer: testIssuer, Subject: "customer-one", LocalUsername: "misspelled", Active: true})
	require.NoError(t, err)
	_, err = s.SavePerson(ctx, 1, Person{TenantID: site.TenantID, Name: "Duplicate", Kind: Employee,
		Issuer: testIssuer, Subject: "customer-two", LocalUsername: "MISSPELLED", Active: true})
	require.ErrorIs(t, err, ErrConflict)
	person.LocalUsername = "corrected"
	_, err = s.SavePerson(ctx, 1, person)
	require.ErrorIs(t, err, ErrConflict)
	current, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Equal(t, "A customer", current.TenantName)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: current.Version, Healthy: true, FailedPersonIDs: []string{person.ID}}))
	_, err = s.SavePerson(ctx, 1, person)
	require.NoError(t, err)
	person.LocalUsername = "second-edition"
	_, err = s.SavePerson(ctx, 1, person)
	require.ErrorIs(t, err, ErrConflict)
}

func TestInviteRetriesSameBusinessIdentityWithoutCrossTenantMerge(t *testing.T) {
	s := openService(t)
	ctx := context.Background()
	site := newSite(t, s, strings.Repeat("a", 64), strings.Repeat("b", 64))
	other := newSite(t, s, strings.Repeat("c", 64), strings.Repeat("d", 64))
	input := InviteInput{ID: uuid.NewString(), TenantID: site.TenantID, Username: "employee",
		Email: "employee@example.invalid", FirstName: "A", LastName: "Name"}
	calls := 0
	provider := func(_ context.Context, id, _, _, _, _ string) (string, string, error) {
		require.Equal(t, input.ID, id)
		calls++
		if calls == 1 {
			return testIssuer, "employee-id", errors.New("delivery")
		}
		return testIssuer, "employee-id", nil
	}
	created, err := s.Invite(ctx, 1, input, provider)
	require.NoError(t, err)
	require.Equal(t, "delivery-failed", created.State)
	siteDraft, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Empty(t, siteDraft.People)

	conflict := input
	conflict.TenantID = other.TenantID
	_, err = s.Invite(ctx, 1, conflict, provider)
	require.ErrorIs(t, err, ErrConflict)
	created, err = s.Invite(ctx, 1, input, provider)
	require.NoError(t, err)
	require.Equal(t, "invited", created.State)
	_, err = s.Invite(ctx, 1, input, provider)
	require.NoError(t, err)
	require.Equal(t, 2, calls)
	ready, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Equal(t, input.ID, ready.People[0].ID)
	unrelated, err := s.Snapshot(ctx, other.ID)
	require.NoError(t, err)
	require.Empty(t, unrelated.People)
}

func TestMachineCredentialsAreNotInterchangeable(t *testing.T) {
	s := openService(t)
	agentRaw := "agent leaf certificate"
	gatewayRaw := "gateway leaf certificate"
	site := newSite(t, s, credentialDigest(agentRaw), credentialDigest(gatewayRaw))
	req := httptest.NewRequest("GET", "https://control.invalid/api/site-control/agent/snapshot", nil)
	req.Header.Set("X-Client-Cert", credentialDigest(agentRaw))
	now := time.Now()
	agent := &x509.Certificate{Raw: []byte(agentRaw), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	req.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{agent}}
	_, err := s.AuthenticateSite(req, false)
	require.ErrorIs(t, err, ErrDenied)
	req.TLS.VerifiedChains = [][]*x509.Certificate{{agent}}
	got, err := s.AuthenticateSite(req, false)
	require.NoError(t, err)
	require.Equal(t, site.ID, got.ID)
	_, err = s.AuthenticateSite(req, true)
	require.ErrorIs(t, err, ErrDenied)
}

func TestEngineerWebGrantReadinessAndRevocation(t *testing.T) {
	s := openService(t)
	ctx := context.Background()
	site := newSite(t, s, strings.Repeat("a", 64), strings.Repeat("b", 64))
	person, actor := newEngineer(t, s)
	require.NoError(t, s.SaveCustomerAssignments(ctx, 1, CustomerAssignmentsInput{
		TenantID: site.TenantID, AdminUserIDs: []uint{actor.ID}, ExpectedAdminUserIDs: []uint{},
	}))
	ackReady(t, s, site.ID, []int64{7})
	check := func(state, reason string, want error) LaunchResult {
		t.Helper()
		rows, err := s.MySites(ctx, actor)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, state, rows[0].State)
		require.Equal(t, reason, rows[0].PendingReason)
		launch, err := s.StartLaunch(ctx, actor, site.ID)
		require.ErrorIs(t, err, want)
		if want != nil {
			require.Empty(t, launch.URL)
		}
		return launch
	}
	check("unauthorized", "", ErrDenied)
	now := time.Now()
	grant, err := s.SaveGrant(ctx, 1, GrantInput{PersonID: person.ID, SiteID: site.ID, Channel: Web,
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour)})
	require.NoError(t, err)
	check("syncing", "version-pending", ErrUnavailable)
	ack := Ack{Version: grant.SiteVersion, Healthy: true, GroupIDs: []int64{7}}
	require.NoError(t, s.Acknowledge(ctx, site.ID, ack))
	check("syncing", "grant-pending", ErrUnavailable)
	ack.FailedPersonIDs = []string{person.ID}
	require.NoError(t, s.Acknowledge(ctx, site.ID, ack))
	check("mapping-error", "mapping-error", ErrUnavailable)
	ack.FailedPersonIDs = nil
	ack.ReadyGrantIDs = []string{grant.ID}
	ack.GroupIDs = []int64{8}
	require.NoError(t, s.Acknowledge(ctx, site.ID, ack))
	check("syncing", "group-unavailable", ErrUnavailable)
	ack.GroupIDs = []int64{7}
	ack.Healthy = false
	require.NoError(t, s.Acknowledge(ctx, site.ID, ack))
	check("offline", "site-offline", ErrUnavailable)
	ack.Healthy = true
	require.NoError(t, s.Acknowledge(ctx, site.ID, ack))
	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, false, false))
	check("offline", "gateway-offline", ErrUnavailable)
	require.NoError(t, s.ReportGatewayHealth(ctx, site.ID, site.GatewayFingerprint, true, false))
	launch := check("ready", "", nil)
	target, err := url.Parse(launch.URL)
	require.NoError(t, err)
	decision, err := s.Consume(ctx, site.ID, ConsumeInput{SiteID: site.ID, Launch: target.Query().Get("launch"),
		Issuer: actor.Issuer, Subject: actor.Subject})
	require.NoError(t, err)
	require.NoError(t, s.Check(ctx, site.ID, decision))
	require.NoError(t, s.Revoke(ctx, 1, grant.ID))
	require.ErrorIs(t, s.Acknowledge(ctx, site.ID, ack), ErrConflict)
	check("unauthorized", "", ErrDenied)
	require.ErrorIs(t, s.Check(ctx, site.ID, decision), ErrDenied)
}
