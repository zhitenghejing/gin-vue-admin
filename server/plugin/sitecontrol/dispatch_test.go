package sitecontrol

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const testDispatcherID uint = 100

type dispatchAccountOptions struct {
	unbound     bool
	disabled    bool
	notAdmitted bool
	noRole      bool
}

func dispatchAccount(t *testing.T, s Service, name string, options dispatchAccountOptions) Actor {
	t.Helper()
	user := identity.SysUser{Username: name, NickName: name, Enable: 1, AuthorityId: 888}
	if options.disabled {
		user.Enable = 2
	}
	require.NoError(t, s.DB.Create(&user).Error)
	if !options.noRole {
		role := identity.SysAuthority{AuthorityId: user.AuthorityId, AuthorityName: "Ordinary user"}
		require.NoError(t, s.DB.Where("authority_id = ?", role.AuthorityId).FirstOrCreate(&role).Error)
		require.NoError(t, s.DB.Create(&identity.SysUserAuthority{SysUserId: user.ID, SysAuthorityAuthorityId: role.AuthorityId}).Error)
	}
	actor := Actor{ID: user.ID, Issuer: testIssuer, Subject: "subject-" + name}
	if options.unbound {
		return actor
	}
	bindingKey := strconv.FormatUint(uint64(user.ID), 10)
	account := identity.IdentityAccount{Issuer: actor.Issuer, Subject: actor.Subject, AdminUserID: user.ID, AdminBindingKey: &bindingKey}
	require.NoError(t, s.DB.Create(&account).Error)
	if !options.notAdmitted {
		require.NoError(t, s.DB.Create(&identity.ConsoleAdmission{IdentityAccountID: account.ID, Active: true}).Error)
	}
	actor.SessionID = uuid.NewString()
	session := identity.AuthSession{ID: actor.SessionID, Kind: "admin", IdentityAccountID: account.ID,
		UserID: user.ID, AuthorityID: user.AuthorityId, ExpiresAt: time.Now().Add(time.Hour)}
	require.NoError(t, s.DB.Create(&session).Error)
	return actor
}

func dispatchPerson(t *testing.T, s Service, actor Actor) Person {
	t.Helper()
	var person Person
	require.NoError(t, s.DB.First(&person, "admin_user_id = ?", actor.ID).Error)
	return person
}

func TestDispatchFindsEligibleExistingAccountsWithoutPriorRosterEntry(t *testing.T) {
	s := openService(t)
	ctx := context.Background()
	eligible := dispatchAccount(t, s, "linked-engineer", dispatchAccountOptions{})
	unbound := dispatchAccount(t, s, "unbound", dispatchAccountOptions{unbound: true})
	disabled := dispatchAccount(t, s, "disabled", dispatchAccountOptions{disabled: true})
	notAdmitted := dispatchAccount(t, s, "not-admitted", dispatchAccountOptions{notAdmitted: true})
	noRole := dispatchAccount(t, s, "no-role", dispatchAccountOptions{noRole: true})

	candidates, err := s.Engineers(ctx)
	require.NoError(t, err)
	var ids []uint
	for _, c := range candidates {
		ids = append(ids, c.AdminUserID)
	}
	require.ElementsMatch(t, []uint{eligible.ID, unbound.ID, notAdmitted.ID, noRole.ID}, ids)
	var rosterCount int64
	require.NoError(t, s.DB.Model(&Person{}).Count(&rosterCount).Error)
	require.Zero(t, rosterCount)

	tenant, err := s.SaveTenant(ctx, testDispatcherID, Tenant{Name: "Customer without a site"})
	require.NoError(t, err)
	require.ErrorIs(t, s.SaveCustomerAssignments(ctx, testDispatcherID, CustomerAssignmentsInput{TenantID: tenant.ID, AdminUserIDs: []uint{disabled.ID}, ExpectedAdminUserIDs: []uint{}}), ErrDenied)
	require.NoError(t, s.SaveCustomerAssignments(ctx, testDispatcherID, CustomerAssignmentsInput{TenantID: tenant.ID, AdminUserIDs: ids, ExpectedAdminUserIDs: []uint{}}))
	var unlinked CustomerAssignment
	require.NoError(t, s.DB.First(&unlinked, "tenant_id = ? AND admin_user_id = ?", tenant.ID, unbound.ID).Error)
	require.Empty(t, unlinked.PersonID)
	require.True(t, unlinked.Active)
	var count int64
	require.NoError(t, s.DB.Model(&Grant{}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, s.DB.Model(&identity.ConsoleAdmission{}).Count(&count).Error)
	require.EqualValues(t, 3, count)
	person := dispatchPerson(t, s, eligible)
	require.Equal(t, eligible.Subject, person.Subject)
	require.Equal(t, Engineer, person.Kind)
	require.Empty(t, person.TenantID)

	items, err := s.MySites(ctx, eligible)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, tenant.ID, items[0].TenantID)
	require.Equal(t, "no-site", items[0].State)
	require.Empty(t, items[0].SiteID)

	site, err := s.SaveSite(ctx, testDispatcherID, SiteInput{TenantID: tenant.ID, Name: "Night",
		RemoteOrigin: "https://new-site.invalid", Consent: "approved",
		AgentFingerprint: strings.Repeat("a", 64), GatewayFingerprint: strings.Repeat("b", 64),
	})
	require.NoError(t, err)
	ackReady(t, s, site.ID, []int64{7})
	items, err = s.MySites(ctx, eligible)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, site.ID, items[0].SiteID)
	require.Equal(t, "unauthorized", items[0].State)
	_, err = s.StartLaunch(ctx, eligible, site.ID)
	require.ErrorIs(t, err, ErrDenied)
}

func grantForDispatch(t *testing.T, s Service, site Site, person Person, channel string) Grant {
	t.Helper()
	now := time.Now()
	grant, err := s.SaveGrant(context.Background(), testDispatcherID, GrantInput{
		SiteID: site.ID, PersonID: person.ID, Channel: channel,
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour),
	})
	require.NoError(t, err)
	return grant
}

func TestDispatchRemovalRevokesOnlyRemovedEngineersGrants(t *testing.T) {
	s := openService(t)
	ctx := context.Background()
	first := dispatchAccount(t, s, "first-engineer", dispatchAccountOptions{})
	second := dispatchAccount(t, s, "second-engineer", dispatchAccountOptions{})
	newEngineer := dispatchAccount(t, s, "new-engineer", dispatchAccountOptions{})
	disabled := dispatchAccount(t, s, "disabled-engineer", dispatchAccountOptions{disabled: true})
	site := newSite(t, s, strings.Repeat("a", 64), strings.Repeat("b", 64))
	otherSite := newSite(t, s, strings.Repeat("c", 64), strings.Repeat("d", 64))
	both := []uint{first.ID, second.ID}
	require.NoError(t, s.SaveCustomerAssignments(ctx, testDispatcherID, CustomerAssignmentsInput{
		TenantID: site.TenantID, AdminUserIDs: both, ExpectedAdminUserIDs: []uint{},
	}))
	require.NoError(t, s.SaveCustomerAssignments(ctx, testDispatcherID, CustomerAssignmentsInput{
		TenantID: otherSite.TenantID, AdminUserIDs: []uint{first.ID}, ExpectedAdminUserIDs: []uint{},
	}))
	firstPerson := dispatchPerson(t, s, first)
	secondPerson := dispatchPerson(t, s, second)
	ackReady(t, s, site.ID, []int64{7})
	ackReady(t, s, otherSite.ID, []int64{8})
	removedWeb := grantForDispatch(t, s, site, firstPerson, Web)
	removedMobile := grantForDispatch(t, s, site, firstPerson, Mobile)
	removedNotify := grantForDispatch(t, s, site, firstPerson, Notify)
	retainedMobile := grantForDispatch(t, s, site, secondPerson, Mobile)
	otherMobile := grantForDispatch(t, s, otherSite, firstPerson, Mobile)
	require.ErrorIs(t, s.SaveCustomerAssignments(ctx, testDispatcherID, CustomerAssignmentsInput{
		TenantID: site.TenantID, AdminUserIDs: []uint{second.ID}, ExpectedAdminUserIDs: both, ExpectedSiteVersion: &site.Version,
	}), ErrConflict)
	ackReady(t, s, site.ID, []int64{7}, removedWeb.ID, removedMobile.ID, removedNotify.ID, retainedMobile.ID)
	ackReady(t, s, otherSite.ID, []int64{8}, otherMobile.ID)

	err := s.SaveCustomerAssignments(ctx, testDispatcherID, CustomerAssignmentsInput{
		TenantID: site.TenantID, AdminUserIDs: []uint{second.ID, newEngineer.ID, disabled.ID}, ExpectedAdminUserIDs: both,
	})
	require.ErrorIs(t, err, ErrDenied)
	var addedPeople int64
	require.NoError(t, s.DB.Model(&Person{}).Where("admin_user_id = ?", newEngineer.ID).Count(&addedPeople).Error)
	require.Zero(t, addedPeople)
	_, _, err = s.ChannelSite(ctx, firstPerson.ID, site.ID, Mobile)
	require.NoError(t, err)

	require.NoError(t, s.SaveCustomerAssignments(ctx, testDispatcherID, CustomerAssignmentsInput{
		TenantID: site.TenantID, AdminUserIDs: []uint{second.ID}, ExpectedAdminUserIDs: both,
	}))
	err = s.SaveCustomerAssignments(ctx, testDispatcherID, CustomerAssignmentsInput{
		TenantID: site.TenantID, AdminUserIDs: []uint{first.ID}, ExpectedAdminUserIDs: both,
	})
	require.ErrorIs(t, err, ErrConflict)
	ackReady(t, s, site.ID, []int64{7}, retainedMobile.ID)
	for _, removed := range []Grant{removedWeb, removedMobile, removedNotify} {
		history, total, err := s.GrantHistory(ctx, removed.ID, 1, 10)
		require.NoError(t, err)
		require.EqualValues(t, 2, total)
		require.False(t, history[0].Active)
	}
	_, err = s.StartLaunch(ctx, first, site.ID)
	require.ErrorIs(t, err, ErrDenied)
	_, _, err = s.ChannelSite(ctx, firstPerson.ID, site.ID, Notify)
	require.ErrorIs(t, err, ErrDenied)
	_, _, err = s.ChannelSite(ctx, firstPerson.ID, otherSite.ID, Mobile)
	require.NoError(t, err)
	_, _, err = s.ChannelSite(ctx, secondPerson.ID, site.ID, Mobile)
	require.NoError(t, err)

	require.NoError(t, s.SaveCustomerAssignments(ctx, testDispatcherID, CustomerAssignmentsInput{
		TenantID: site.TenantID, AdminUserIDs: both, ExpectedAdminUserIDs: []uint{second.ID},
	}))
	_, _, err = s.ChannelSite(ctx, firstPerson.ID, site.ID, Mobile)
	require.ErrorIs(t, err, ErrDenied)
	_, err = s.StartLaunch(ctx, first, site.ID)
	require.ErrorIs(t, err, ErrDenied)

	require.NoError(t, s.DB.Model(&identity.SysUser{}).Where("id = ?", second.ID).Update("enable", 2).Error)
	_, _, err = s.ChannelSite(ctx, secondPerson.ID, site.ID, Mobile)
	require.ErrorIs(t, err, ErrDenied)
	items, err := s.MySites(ctx, second)
	require.NoError(t, err)
	require.Empty(t, items)
}

func TestDispatchRejectsConcurrentChangesBasedOnSameRoster(t *testing.T) {
	s := openService(t)
	ctx := context.Background()
	first := dispatchAccount(t, s, "first-engineer", dispatchAccountOptions{})
	second := dispatchAccount(t, s, "second-engineer", dispatchAccountOptions{})
	third := dispatchAccount(t, s, "third-engineer", dispatchAccountOptions{})
	tenant, err := s.SaveTenant(ctx, testDispatcherID, Tenant{Name: "Customer"})
	require.NoError(t, err)
	initial := []uint{first.ID, second.ID}
	require.NoError(t, s.SaveCustomerAssignments(ctx, testDispatcherID, CustomerAssignmentsInput{
		TenantID: tenant.ID, AdminUserIDs: initial, ExpectedAdminUserIDs: []uint{},
	}))

	start := make(chan struct{})
	outcomes := make(chan error, 2)
	for _, retained := range initial {
		go func(retained uint) {
			<-start
			outcomes <- s.SaveCustomerAssignments(ctx, testDispatcherID, CustomerAssignmentsInput{
				TenantID: tenant.ID, AdminUserIDs: []uint{retained, third.ID}, ExpectedAdminUserIDs: initial,
			})
		}(retained)
	}
	close(start)
	firstResult, secondResult := <-outcomes, <-outcomes
	if firstResult == nil {
		require.ErrorIs(t, secondResult, ErrConflict)
	} else {
		require.ErrorIs(t, firstResult, ErrConflict)
		require.NoError(t, secondResult)
	}
	firstItems, err := s.MySites(ctx, first)
	require.NoError(t, err)
	secondItems, err := s.MySites(ctx, second)
	require.NoError(t, err)
	require.Equal(t, 1, len(firstItems)+len(secondItems))
	thirdItems, err := s.MySites(ctx, third)
	require.NoError(t, err)
	require.Len(t, thirdItems, 1)
	require.Equal(t, tenant.ID, thirdItems[0].TenantID)
}

func TestDispatchMigrationPreservesLegacyGrantsWithoutResurrectingRemovedAssignments(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	s := Service{DB: db}
	require.NoError(t, db.AutoMigrate(&Tenant{}, &Site{}, &Person{}, &legacyAssignment{}, &Grant{}, &GrantRevision{},
		&identity.SysUser{}, &identity.SysAuthority{}, &identity.SysUserAuthority{}, &identity.IdentityAccount{},
		&identity.ConsoleAdmission{}, &identity.AuthSession{}))
	actor := dispatchAccount(t, s, "legacy-engineer", dispatchAccountOptions{})
	tenant := Tenant{ID: uuid.NewString(), Name: "Legacy customer"}
	site := Site{ID: uuid.NewString(), TenantID: tenant.ID, Name: "Legacy site", RemoteOrigin: "https://old-site.invalid",
		Consent: "approved", AgentFingerprint: strings.Repeat("a", 64), GatewayFingerprint: strings.Repeat("b", 64), Version: 1}
	person := Person{ID: uuid.NewString(), Name: "Legacy engineer", Issuer: actor.Issuer, Subject: actor.Subject,
		Kind: Engineer, AdminUserID: &actor.ID, Active: true}
	assignment := legacyAssignment{PersonID: person.ID, SiteID: site.ID, Active: true}
	now := time.Now().UTC()
	grant := Grant{ID: uuid.NewString(), PersonID: person.ID, SiteID: site.ID, TenantID: tenant.ID, Channel: Web,
		Version: 1, SiteVersion: 1, StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour),
		GroupIDs: []int64{7}, Consent: site.Consent, Active: true, ActorID: testDispatcherID}
	require.NoError(t, db.Create(&tenant).Error)
	require.NoError(t, db.Create(&site).Error)
	require.NoError(t, db.Create(&person).Error)
	require.NoError(t, db.Create(&assignment).Error)
	require.NoError(t, db.Create(&grant).Error)
	require.NoError(t, recordRevision(db, grant))

	require.NoError(t, s.Migrate())
	snapshot, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Len(t, snapshot.People, 1)
	require.Equal(t, person.ID, snapshot.People[0].ID)
	require.Len(t, snapshot.Grants, 1)
	require.Equal(t, grant.ID, snapshot.Grants[0].ID)

	require.NoError(t, s.SaveCustomerAssignments(ctx, testDispatcherID, CustomerAssignmentsInput{
		TenantID: tenant.ID, AdminUserIDs: []uint{}, ExpectedAdminUserIDs: []uint{actor.ID},
	}))
	require.NoError(t, s.Migrate())
	items, err := s.MySites(ctx, actor)
	require.NoError(t, err)
	require.Empty(t, items)
	snapshot, err = s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Empty(t, snapshot.People)
	require.Empty(t, snapshot.Grants)
	history, total, err := s.GrantHistory(ctx, grant.ID, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.False(t, history[0].Active)
}
