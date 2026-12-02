package sitecontrol

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestRevokeEngineerGrantsKeepsOtherPersonnelAccess(t *testing.T) {
	s := openService(t)
	engineer, _ := newEngineer(t, s)
	first := newSite(t, s, strings.Repeat("a", 64), strings.Repeat("b", 64))
	second := newSite(t, s, strings.Repeat("c", 64), strings.Repeat("d", 64))
	grants := []Grant{
		{ID: uuid.NewString(), PersonID: engineer.ID, SiteID: first.ID, TenantID: first.TenantID, Channel: Web, Version: 2, Active: true},
		{ID: uuid.NewString(), PersonID: engineer.ID, SiteID: first.ID, TenantID: first.TenantID, Channel: Notify, Version: 3, Active: true},
		{ID: uuid.NewString(), PersonID: engineer.ID, SiteID: second.ID, TenantID: second.TenantID, Channel: Mobile, Version: 1, Active: true},
	}
	other := Grant{ID: uuid.NewString(), PersonID: uuid.NewString(), SiteID: first.ID, TenantID: first.TenantID, Channel: Notify, Version: 1, Active: true}
	require.NoError(t, s.DB.Create(&grants).Error)
	require.NoError(t, s.DB.Create(&other).Error)

	const reviewerID uint = 17
	for range 2 {
		require.NoError(t, s.DB.Transaction(func(tx *gorm.DB) error {
			return RevokeEngineerGrants(tx, reviewerID, *engineer.AdminUserID)
		}))
	}

	for _, old := range grants {
		var current Grant
		require.NoError(t, s.DB.First(&current, "id = ?", old.ID).Error)
		require.False(t, current.Active)
		require.Equal(t, old.Version+1, current.Version)
		require.Equal(t, reviewerID, current.ActorID)
		var revision GrantRevision
		require.NoError(t, s.DB.First(&revision, "grant_id = ?", old.ID).Error)
		require.False(t, revision.Active)
	}
	var untouched Grant
	require.NoError(t, s.DB.First(&untouched, "id = ?", other.ID).Error)
	require.True(t, untouched.Active)
	require.Equal(t, other.Version, untouched.Version)
	for _, old := range []Site{first, second} {
		current, err := siteByID(s.DB, old.ID)
		require.NoError(t, err)
		require.Equal(t, old.Version+1, current.Version)
	}
}
