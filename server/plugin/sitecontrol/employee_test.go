package sitecontrol

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type employeeDirectoryFixture struct {
	profile      system.CustomerEmployeeIdentity
	input        system.CustomerEmployeeIdentityInput
	prepareError error
	enableError  error
	resetError   error
	prepareCalls int
	enableCalls  int
	resetCalls   int
}

func (d *employeeDirectoryFixture) PrepareCustomerEmployee(_ context.Context, input system.CustomerEmployeeIdentityInput) (system.CustomerEmployeeIdentity, error) {
	d.prepareCalls++
	d.input = input
	return d.profile, d.prepareError
}

func (d *employeeDirectoryFixture) EnableCustomerEmployee(context.Context, string, string, string) error {
	d.enableCalls++
	return d.enableError
}

func (d *employeeDirectoryFixture) ResetCustomerEmployeePassword(context.Context, *gorm.DB, string, string, string) error {
	d.resetCalls++
	return d.resetError
}

func newEmployeeOpening(t *testing.T, s Service) (EmployeeOpeningInput, *employeeDirectoryFixture, Site) {
	t.Helper()
	site := newSite(t, s, strings.Repeat("a", 64), strings.Repeat("b", 64))
	input := EmployeeOpeningInput{EmployeeBasics: EmployeeBasics{
		ID: uuid.NewString(), TenantID: site.TenantID, Username: " Ward.Employee ", FirstName: "三", LastName: "张",
		Phone: "+86 123456789",
	}, Password: "Test!InitialPassword"}
	return input, &employeeDirectoryFixture{profile: system.CustomerEmployeeIdentity{
		Issuer: testIssuer, Subject: "new-directory-employee", Created: true,
	}}, site
}

func TestOpenCustomerEmployeeWithoutEmailAndScopeByTenant(t *testing.T) {
	ctx := context.Background()
	s := openService(t)
	input, directory, site := newEmployeeOpening(t, s)
	other := newSite(t, s, strings.Repeat("c", 64), strings.Repeat("d", 64))
	opening, err := s.OpenEmployee(ctx, 100, input, directory)
	require.NoError(t, err)
	require.Equal(t, openingReady, opening.State)
	require.False(t, opening.Recovered)
	require.Equal(t, "ward.employee", directory.input.Username)
	require.Empty(t, opening.Email)
	require.Equal(t, input.Password, directory.input.Password)

	var account identity.IdentityAccount
	require.NoError(t, s.DB.First(&account, "issuer = ? AND subject = ?", testIssuer, directory.profile.Subject).Error)
	require.True(t, account.CustomerEmployee)
	require.Zero(t, account.AdminUserID)
	person, err := personByID(s.DB, input.ID)
	require.NoError(t, err)
	require.True(t, person.Active)
	require.Equal(t, Employee, person.Kind)
	require.Equal(t, "张三", person.Name)
	require.Equal(t, site.TenantID, person.TenantID)
	snapshot, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Equal(t, site.Version+1, snapshot.Version)
	require.Len(t, snapshot.People, 1)
	require.Equal(t, "ward.employee", snapshot.People[0].Username)
	require.Empty(t, snapshot.People[0].LocalUsername)
	require.Empty(t, snapshot.Grants)
	otherSnapshot, err := s.Snapshot(ctx, other.ID)
	require.NoError(t, err)
	require.Empty(t, otherSnapshot.People)
	require.ErrorIs(t, scopeAllowed(s.DB, other, person, false), ErrDenied)
	require.NoError(t, scopeAllowed(s.DB, site, person, true))
	require.ErrorIs(t, scopeAllowed(s.DB, other, person, true), ErrDenied)

	var persisted EmployeeOpening
	require.NoError(t, s.DB.First(&persisted, "id = ?", input.ID).Error)
	payload, err := json.Marshal(persisted)
	require.NoError(t, err)
	require.NotContains(t, string(payload), input.Password)
	require.NotContains(t, string(payload), directory.profile.Subject)
	require.False(t, s.DB.Migrator().HasColumn(&EmployeeOpening{}, "password"))
}

func TestNewEmployeeReservesSiteAccountNames(t *testing.T) {
	s := openService(t)
	input, directory, _ := newEmployeeOpening(t, s)
	for _, name := range []string{"Root", "admin", "ZT_Engineer", "zt_工程师", "two words", strings.Repeat("x", 65)} {
		input.Username = name
		_, err := s.OpenEmployee(context.Background(), 100, input, directory)
		require.Error(t, err, name)
	}
	require.Zero(t, directory.prepareCalls)
}

func TestEmployeeOpeningRetriesUnconfirmedEnableWithoutOverwritingCredentials(t *testing.T) {
	ctx := context.Background()
	s := openService(t)
	input, directory, site := newEmployeeOpening(t, s)
	directory.enableError = system.ErrIdentityUnavailable
	opening, err := s.OpenEmployee(ctx, 100, input, directory)
	require.ErrorIs(t, err, system.ErrIdentityUnavailable)
	require.Equal(t, openingFailed, opening.State)
	require.False(t, opening.NeedsPassword)
	person, err := personByID(s.DB, input.ID)
	require.NoError(t, err)
	require.False(t, person.Active)
	snapshot, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.False(t, snapshot.People[0].Active)

	other, err := s.SaveTenant(ctx, 100, Tenant{Name: "Other tenant"})
	require.NoError(t, err)
	mismatched := input
	mismatched.TenantID = other.ID
	_, err = s.OpenEmployee(ctx, 100, mismatched, directory)
	require.ErrorIs(t, err, ErrConflict)

	directory.enableError = nil
	input.Password = ""
	opening, err = s.OpenEmployee(ctx, 100, input, directory)
	require.NoError(t, err)
	require.Equal(t, openingReady, opening.State)
	require.True(t, opening.Recovered)
	require.Equal(t, 1, directory.prepareCalls)
	require.Equal(t, 2, directory.enableCalls)
	require.NoError(t, s.DB.Model(&Person{}).Where("id = ?", input.ID).Update("active", false).Error)
	_, err = s.OpenEmployee(ctx, 100, input, directory)
	require.NoError(t, err)
	person, err = personByID(s.DB, input.ID)
	require.NoError(t, err)
	require.False(t, person.Active)
	require.Equal(t, 2, directory.enableCalls)
}

func TestEmployeeOpeningRefusesExistingCompanyBinding(t *testing.T) {
	ctx := context.Background()
	s := openService(t)
	input, directory, _ := newEmployeeOpening(t, s)
	require.NoError(t, s.DB.Create(&identity.IdentityAccount{
		Issuer: testIssuer, Subject: directory.profile.Subject, AdminUserID: 123,
	}).Error)
	_, err := s.OpenEmployee(ctx, 100, input, directory)
	require.ErrorIs(t, err, system.ErrCustomerIdentityConflict)
	require.Zero(t, directory.enableCalls)
	_, err = personByID(s.DB, input.ID)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestEmployeeResetInvalidatesAccessAndAdvancesSessionVersion(t *testing.T) {
	ctx := context.Background()
	s := openService(t)
	input, directory, site := newEmployeeOpening(t, s)
	_, err := s.OpenEmployee(ctx, 100, input, directory)
	require.NoError(t, err)
	reset := EmployeePasswordResetInput{TenantID: uuid.NewString(), PersonID: input.ID, Password: "Test!NewPassword"}
	require.ErrorIs(t, s.ResetEmployeePassword(ctx, 100, reset, directory), ErrDenied)
	require.Zero(t, directory.resetCalls)

	reset.TenantID = site.TenantID
	require.ErrorIs(t, s.ResetEmployeePassword(ctx, 100, reset, directory), errEmployeeSiteUpgrade)
	require.Zero(t, directory.resetCalls)
	bound, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.NoError(t, s.Acknowledge(ctx, site.ID, Ack{Version: bound.Version, Healthy: true, EmployeeSessionRevocation: true}))
	directory.resetError = system.ErrIdentityUnavailable
	require.ErrorIs(t, s.ResetEmployeePassword(ctx, 100, reset, directory), directory.resetError)
	snapshot, err := s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.Len(t, snapshot.People, 1)
	require.False(t, snapshot.People[0].Active)
	require.EqualValues(t, 1, snapshot.People[0].SessionVersion)
	person, err := personByID(s.DB, input.ID)
	require.NoError(t, err)
	require.True(t, person.PasswordResetPending)
	require.ErrorIs(t, scopeAllowed(s.DB, site, person, false), ErrDenied)

	directory.resetError = nil
	require.NoError(t, s.ResetEmployeePassword(ctx, 100, reset, directory))
	snapshot, err = s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.True(t, snapshot.People[0].Active)
	require.EqualValues(t, 1, snapshot.People[0].SessionVersion)
	require.NoError(t, s.ResetEmployeePassword(ctx, 100, reset, directory))
	snapshot, err = s.Snapshot(ctx, site.ID)
	require.NoError(t, err)
	require.EqualValues(t, 2, snapshot.People[0].SessionVersion)
}

func TestEmployeeRejectionDoesNotLeaveTasks(t *testing.T) {
	s := openService(t)
	input, directory, _ := newEmployeeOpening(t, s)
	for _, rejection := range []error{system.ErrIdentityUsernameTaken, system.ErrCustomerProfileRejected, system.ErrCustomerPasswordRejected} {
		directory.prepareError = rejection
		_, err := s.OpenEmployee(t.Context(), 1, input, directory)
		require.ErrorIs(t, err, rejection)
		require.ErrorIs(t, s.DB.First(&EmployeeOpening{}, "id = ?", input.ID).Error, gorm.ErrRecordNotFound)
	}
	directory.prepareError = nil
	input.Username = "corrected"
	_, err := s.OpenEmployee(t.Context(), 1, input, directory)
	require.NoError(t, err)
	var data Overview
	require.NoError(t, loadOverviewPeople(s.DB, &data))
	require.Len(t, data.EmployeeOpenings, 1)
	require.Equal(t, "corrected", data.EmployeeOpenings[0].Username)
	require.Len(t, data.People, 1)
}

func TestOverviewExcludesPartialEmployeeAndPreservesDirectRegistration(t *testing.T) {
	s := openService(t)
	input, directory, site := newEmployeeOpening(t, s)
	direct, err := s.SavePerson(t.Context(), 1, Person{Name: "Direct", Kind: Employee, TenantID: site.TenantID, Issuer: testIssuer, Subject: "direct", Active: true})
	require.NoError(t, err)
	directory.enableError = system.ErrIdentityUnavailable
	_, err = s.OpenEmployee(t.Context(), 1, input, directory)
	require.ErrorIs(t, err, system.ErrIdentityUnavailable)
	var data Overview
	require.NoError(t, loadOverviewPeople(s.DB, &data))
	require.Empty(t, data.EmployeeOpenings)
	require.Len(t, data.People, 1)
	require.Equal(t, direct.ID, data.People[0].ID)
	directory.enableError = nil
	_, err = s.OpenEmployee(t.Context(), 1, input, directory)
	require.NoError(t, err)
	require.NoError(t, loadOverviewPeople(s.DB, &data))
	require.Len(t, data.EmployeeOpenings, 1)
	require.Len(t, data.People, 2)
	require.Equal(t, 1, directory.prepareCalls)
}
