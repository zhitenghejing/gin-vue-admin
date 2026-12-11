package sitecontrol

import (
	"errors"

	system "github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"gorm.io/gorm"
)

func init() {
	system.RegisterManagedAdminGrantRevoker(RevokeEngineerGrants)
}

// RevokeEngineerGrants removes site access after company account offboarding.
// The caller locks the console user and commits the account change in the same transaction.
func RevokeEngineerGrants(tx *gorm.DB, actor, adminUserID uint) error {
	if !tx.Migrator().HasTable(&Person{}) {
		return nil
	}
	var person Person
	if err := tx.First(&person, "kind = ? AND admin_user_id = ?", Engineer, adminUserID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	grantedSites := tx.Model(&Grant{}).Select("site_id").Where("person_id = ? AND active = ?", person.ID, true)
	var siteIDs []string
	if err := lock(tx).Model(&Site{}).Where("id IN (?)", grantedSites).Order("id").Pluck("id", &siteIDs).Error; err != nil {
		return err
	}
	if err := revokeGrants(tx, actor, "person_id = ?", person.ID); err != nil {
		return err
	}
	for _, siteID := range siteIDs {
		if err := bump(tx, siteID); err != nil {
			return err
		}
	}
	return nil
}
