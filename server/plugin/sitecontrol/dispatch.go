package sitecontrol

import (
	"context"
	"errors"
	"slices"

	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type EngineerCandidate struct {
	AdminUserID uint   `json:"adminUserId"`
	Name        string `json:"name"`
	Username    string `json:"username"`
}

type engineerIdentity struct {
	EngineerCandidate `gorm:"embedded"`
	Issuer            string
	Subject           string
}

// Company identity is independent of site assignments and the current console role.
func companyIdentities(db *gorm.DB) *gorm.DB {
	return db.Table("identity_accounts AS account").
		Joins("JOIN sys_users AS usr ON usr.id = account.admin_user_id AND usr.enable = ? AND usr.deleted_at IS NULL", 1).
		Where("account.deleted_at IS NULL AND account.issuer <> '' AND account.subject <> ''")
}

func admittedEngineers(db *gorm.DB) *gorm.DB {
	return companyIdentities(db).
		Joins("JOIN console_admissions AS admission ON admission.identity_account_id = account.id AND admission.active = ?", true).
		Where("NOT EXISTS (SELECT 1 FROM site_control_people AS employee WHERE employee.kind = ? AND employee.issuer = account.issuer AND employee.subject = account.subject)", Employee)
}

const dispatchProfile = "usr.id AS admin_user_id, COALESCE(NULLIF(usr.nick_name, ''), usr.username) AS name, usr.username"

// Dispatch is an operational assignment. Only access grants require a
// verified identity, admission and permissions.
func dispatchUsers(db *gorm.DB) *gorm.DB {
	return db.Table("sys_users AS usr").Where("usr.enable = ? AND usr.deleted_at IS NULL", 1)
}

func (s Service) Engineers(ctx context.Context) ([]EngineerCandidate, error) {
	candidates := []EngineerCandidate{}
	err := dispatchUsers(s.DB.WithContext(ctx)).Select(dispatchProfile).Order("usr.username, usr.id").Scan(&candidates).Error
	return candidates, err
}

// Store the assignment by account ID even before an identity is linked.
// Never manufacture a login identity or reuse a customer's site principal.
func (s Service) assignmentPerson(tx *gorm.DB, userID uint) (string, error) {
	query := companyIdentities(tx).Where("usr.id = ?", userID)
	if s.Issuer != "" {
		query = query.Where("account.issuer = ?", s.Issuer)
	}
	var linked []engineerIdentity
	if err := query.Select(dispatchProfile + ", account.issuer, account.subject").Limit(2).Scan(&linked).Error; err != nil {
		return "", err
	}
	if len(linked) != 1 {
		return "", nil
	}
	person, err := ensureEngineer(tx, linked[0])
	if errors.Is(err, ErrConflict) {
		return "", nil
	}
	return person.ID, err
}

func currentEngineer(db *gorm.DB, person Person, requireAdmission bool) error {
	if person.Kind != Engineer || person.AdminUserID == nil || !person.Active {
		return ErrDenied
	}
	query := companyIdentities(db)
	if requireAdmission {
		query = admittedEngineers(db)
	}
	var count int64
	if err := query.Where("account.admin_user_id = ? AND account.issuer = ? AND account.subject = ?",
		*person.AdminUserID, person.Issuer, person.Subject).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return ErrDenied
	}
	return nil
}

func currentEngineerProfile(db *gorm.DB, person Person) (EngineerCandidate, error) {
	if person.Kind != Engineer || person.AdminUserID == nil || !person.Active {
		return EngineerCandidate{}, ErrDenied
	}
	var profiles []EngineerCandidate
	err := companyIdentities(db).
		Where("account.admin_user_id = ? AND account.issuer = ? AND account.subject = ?",
			*person.AdminUserID, person.Issuer, person.Subject).
		Select("usr.id AS admin_user_id, COALESCE(NULLIF(usr.nick_name, ''), usr.username) AS name, usr.username").
		Limit(2).Scan(&profiles).Error
	if err != nil {
		return EngineerCandidate{}, err
	}
	if len(profiles) != 1 {
		return EngineerCandidate{}, ErrDenied
	}
	return profiles[0], nil
}

type CustomerAssignmentsInput struct {
	ExpectedSiteVersion  *uint64 `json:"expectedSiteVersion"`
	TenantID             string  `json:"tenantId"`
	AdminUserIDs         []uint  `json:"adminUserIds"`
	ExpectedAdminUserIDs []uint  `json:"expectedAdminUserIds"`
}

func assignmentIDs(ids []uint) ([]uint, error) {
	if ids == nil || len(ids) > 2000 {
		return nil, ErrInvalid
	}
	ordered := slices.Clone(ids)
	slices.Sort(ordered)
	if slices.Contains(ordered, 0) || len(slices.Compact(ordered)) != len(ids) {
		return nil, ErrInvalid
	}
	return ordered, nil
}

// SaveCustomerAssignments replaces the active roster if it still matches the
// roster the administrator reviewed. Grants remain separate from assignments.
func (s Service) SaveCustomerAssignments(ctx context.Context, actor uint, input CustomerAssignmentsInput) error {
	if !idOK(input.TenantID) {
		return ErrInvalid
	}
	want, err := assignmentIDs(input.AdminUserIDs)
	if err != nil {
		return err
	}
	expected, err := assignmentIDs(input.ExpectedAdminUserIDs)
	if err != nil {
		return err
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize with disabling a user and issuing grants before taking station locks.
		userIDs := append(slices.Clone(want), expected...)
		slices.Sort(userIDs)
		var users []identity.SysUser
		if len(userIDs) != 0 {
			if err := lock(tx).Select("id", "enable").Where("id IN ?", slices.Compact(userIDs)).Order("id").Find(&users).Error; err != nil {
				return err
			}
		}
		var tenant Tenant
		if err := lock(tx).First(&tenant, "id = ?", input.TenantID).Error; err != nil {
			return err
		}
		var active []CustomerAssignment
		if err := lock(tx).Where("tenant_id = ? AND active = ?", tenant.ID, true).
			Order("admin_user_id").Find(&active).Error; err != nil {
			return err
		}
		current := make([]uint, 0, len(active))
		for _, assignment := range active {
			current = append(current, assignment.AdminUserID)
		}
		if !slices.Equal(current, expected) {
			return ErrConflict
		}
		if slices.Equal(current, want) {
			return nil
		}

		enabled := make(map[uint]bool, len(users))
		for _, u := range users {
			enabled[u.ID] = u.Enable == 1
		}
		var added []CustomerAssignment
		for _, userID := range want {
			if _, retained := slices.BinarySearch(current, userID); retained {
				continue
			}
			if !enabled[userID] {
				return ErrDenied
			}
			personID, err := s.assignmentPerson(tx, userID)
			if err != nil {
				return err
			}
			added = append(added, CustomerAssignment{TenantID: tenant.ID, AdminUserID: userID, PersonID: personID, Active: true})
		}

		var site Site
		if err := lock(tx).First(&site, "tenant_id = ?", tenant.ID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		for _, assignment := range active {
			if _, retained := slices.BinarySearch(want, assignment.AdminUserID); retained {
				continue
			}
			if input.ExpectedSiteVersion != nil && *input.ExpectedSiteVersion != site.Version {
				return ErrConflict
			}
			if err := tx.Model(&assignment).Update("active", false).Error; err != nil {
				return err
			}
			if assignment.PersonID != "" {
				if err := revokeGrants(tx, actor, "tenant_id = ? AND person_id = ?", tenant.ID, assignment.PersonID); err != nil {
					return err
				}
			}
			if err := recordAudit(tx, Audit{ActorID: actor, Action: "assignment.end", TenantID: tenant.ID, SiteID: site.ID, PersonID: assignment.PersonID}); err != nil {
				return err
			}
		}
		for _, assignment := range added {
			if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "admin_user_id"}},
				DoUpdates: clause.AssignmentColumns([]string{"person_id", "active"})}).Create(&assignment).Error; err != nil {
				return err
			}
			if err := recordAudit(tx, Audit{ActorID: actor, Action: "assignment.activate", TenantID: tenant.ID, SiteID: site.ID, PersonID: assignment.PersonID}); err != nil {
				return err
			}
		}
		if site.ID != "" {
			return bump(tx, site.ID)
		}
		return nil
	})
}

func ensureEngineer(tx *gorm.DB, account engineerIdentity) (Person, error) {
	var person Person
	err := lock(tx).First(&person, "admin_user_id = ? OR (issuer = ? AND subject = ?)",
		account.AdminUserID, account.Issuer, account.Subject).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		person = Person{ID: uuid.NewString(), Name: account.Name, Kind: Engineer, Active: true,
			AdminUserID: &account.AdminUserID, Issuer: account.Issuer, Subject: account.Subject}
		return person, tx.Create(&person).Error
	}
	if err != nil {
		return Person{}, err
	}
	if person.Kind != Engineer || person.Issuer != account.Issuer || person.Subject != account.Subject ||
		person.AdminUserID != nil && *person.AdminUserID != account.AdminUserID {
		return Person{}, ErrConflict
	}
	if person.AdminUserID == nil || !person.Active {
		person.AdminUserID, person.Active = &account.AdminUserID, true
		return person, tx.Select("admin_user_id", "active").Updates(&person).Error
	}
	return person, nil
}

func migrateCustomerAssignments(db *gorm.DB) error {
	if !db.Migrator().HasTable(&legacyAssignment{}) {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var assignments []CustomerAssignment
		if err := tx.Table("site_control_assignments AS old").
			Select("site.tenant_id, person.admin_user_id, person.id AS person_id, CASE WHEN old.active AND person.active THEN TRUE ELSE FALSE END AS active").
			Joins("JOIN site_control_sites AS site ON site.id = old.site_id").
			Joins("JOIN site_control_people AS person ON person.id = old.person_id AND person.kind = ? AND person.admin_user_id > 0", Engineer).
			Scan(&assignments).Error; err != nil {
			return err
		}
		if len(assignments) == 0 {
			return nil
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&assignments, 200).Error
	})
}
