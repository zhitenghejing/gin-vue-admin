package sitecontrol

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	openingPending = "pending"
	openingFailed  = "failed"
	openingReady   = "ready"
)

var errEmployeeBusy = errors.New("请先完成开户或密码重置，再删除员工")
var errEmployeePassword = errors.New("请输入至少 8 个字符的临时密码，并符合身份中心的密码策略")
var errEmployeeSiteUpgrade = errors.New("客户夜莺尚未确认支持撤销旧会话，请确认站点已升级并在线")

type EmployeeBasics struct {
	ID        string `json:"id" gorm:"size:36;primaryKey"`
	TenantID  string `json:"tenantId" gorm:"size:36;not null;index"`
	Username  string `json:"username" gorm:"size:120;not null"`
	FirstName string `json:"firstName" gorm:"size:120;not null"`
	LastName  string `json:"lastName" gorm:"size:120;not null"`
	Phone     string `json:"phone" gorm:"size:40"`
	Email     string `json:"email" gorm:"size:254"`
}

type EmployeeOpening struct {
	EmployeeBasics
	State         string `json:"state" gorm:"size:24;not null"`
	Issuer        string `json:"-" gorm:"size:255"`
	Subject       string `json:"-" gorm:"size:191"`
	NeedsPassword bool   `json:"needsPassword" gorm:"-"`
	Recovered     bool   `json:"recovered,omitempty" gorm:"-"`
}

func (EmployeeOpening) TableName() string { return "site_control_employee_openings" }

type EmployeeOpeningInput struct {
	EmployeeBasics
	Password string `json:"password"`
}

type EmployeePasswordResetInput struct {
	TenantID string `json:"tenantId"`
	PersonID string `json:"personId"`
	Password string `json:"password"`
}

type employeeDirectory interface {
	PrepareCustomerEmployee(context.Context, system.CustomerEmployeeIdentityInput) (system.CustomerEmployeeIdentity, error)
	EnableCustomerEmployee(context.Context, string, string, string) error
	ResetCustomerEmployeePassword(context.Context, *gorm.DB, string, string, string) error
}

func validEmployeePassword(password string) bool {
	return len(password) <= 256 && utf8.ValidString(password) && utf8.RuneCountInString(password) >= 8
}

func (info EmployeeBasics) displayName() string {
	separator := " "
	if strings.ContainsFunc(info.LastName, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		separator = ""
	}
	return info.LastName + separator + info.FirstName
}

func normalizeEmployee(info *EmployeeBasics) error {
	info.Username = strings.ToLower(strings.TrimSpace(info.Username))
	info.Phone, info.Email = strings.TrimSpace(info.Phone), strings.TrimSpace(info.Email)
	if !idOK(info.ID) || !idOK(info.TenantID) || info.Username == "" || len(info.Username) > 120 ||
		!textField(&info.FirstName, 120) || !textField(&info.LastName, 120) || len(info.Email) > 254 || len(info.Phone) > 40 {
		return ErrInvalid
	}
	if info.Email != "" {
		address, err := mail.ParseAddress(info.Email)
		if err != nil || address.Address != info.Email || address.Name != "" {
			return ErrInvalid
		}
	}
	return nil
}

func (s Service) OpenEmployee(ctx context.Context, actor uint, input EmployeeOpeningInput, directory employeeDirectory) (EmployeeOpening, error) {
	if err := normalizeEmployee(&input.EmployeeBasics); err != nil {
		return EmployeeOpening{}, err
	}
	if input.Password != "" && !validEmployeePassword(input.Password) {
		return EmployeeOpening{}, errEmployeePassword
	}
	db := s.DB.WithContext(ctx)
	opening, err := reserveEmployeeOpening(db, input)
	if err != nil || opening.State == openingReady {
		opening.Recovered = opening.State == openingReady
		return opening, err
	}

	applied := false
	if opening.Subject == "" {
		if !validEmployeePassword(input.Password) {
			opening.NeedsPassword = true
			return opening, errEmployeePassword
		}
		profile, err := directory.PrepareCustomerEmployee(ctx, system.CustomerEmployeeIdentityInput{
			BusinessID: opening.ID, Username: opening.Username, FirstName: opening.FirstName, LastName: opening.LastName,
			Password: input.Password,
		})
		if err != nil {
			// A definitive rejection created no remote identity. Only uncertain
			// results need a durable request marker for an idempotent retry.
			if errors.Is(err, system.ErrIdentityUsernameTaken) || errors.Is(err, system.ErrCustomerPasswordRejected) || errors.Is(err, system.ErrCustomerProfileRejected) {
				if cleanupErr := db.Delete(&EmployeeOpening{}, "id = ? AND subject = ? AND state = ?", opening.ID, "", openingPending).Error; cleanupErr != nil {
					return EmployeeOpening{}, cleanupErr
				}
				return opening, err
			}
			return employeeOpeningFailed(db, opening, err)
		}
		applied = profile.Created
		opening, err = s.bindEmployeeOpening(db, opening, profile)
		if err != nil {
			return employeeOpeningFailed(db, opening, err)
		}
	}
	if err := directory.EnableCustomerEmployee(ctx, opening.ID, opening.Issuer, opening.Subject); err != nil {
		return employeeOpeningFailed(db, opening, err)
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := lock(tx).First(&opening, "id = ?", input.ID).Error; err != nil {
			return err
		}
		if opening.State == openingReady {
			return nil
		}
		person, err := personByID(lock(tx), opening.ID)
		if err != nil {
			return err
		}
		if person.Kind != Employee || person.TenantID != opening.TenantID || person.Issuer != opening.Issuer || person.Subject != opening.Subject {
			return ErrConflict
		}
		if err := tx.Model(&person).Update("active", true).Error; err != nil {
			return err
		}
		if err := bumpEmployeeSite(tx, person.TenantID); err != nil {
			return err
		}
		if err := tx.Model(&opening).Update("state", openingReady).Error; err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "person.open", TenantID: person.TenantID, PersonID: person.ID})
	})
	if err != nil {
		return employeeOpeningFailed(db, opening, err)
	}
	opening.Recovered = !applied
	return opening, nil
}

func reserveEmployeeOpening(db *gorm.DB, input EmployeeOpeningInput) (EmployeeOpening, error) {
	var opening EmployeeOpening
	err := db.Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lock(tx).First(&tenant, "id = ?", input.TenantID).Error; err != nil {
			return err
		}
		err := lock(tx).First(&opening, "id = ?", input.ID).Error
		if err == nil {
			if opening.EmployeeBasics != input.EmployeeBasics {
				return ErrConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if !validEmployeePassword(input.Password) {
			return errEmployeePassword
		}
		// Existing openings remain resumable. Reserve the site's local recovery
		// and engineer names before creating a new directory identity.
		if input.Username == "root" || input.Username == "admin" || strings.HasPrefix(input.Username, "zt_") ||
			strings.ContainsFunc(input.Username, unicode.IsSpace) || utf8.RuneCountInString(input.Username) > 64 ||
			utf8.RuneCountInString(input.displayName()) > 64 {
			return ErrInvalid
		}
		var legacy int64
		if err := tx.Model(&Invitation{}).Where("id = ?", input.ID).Count(&legacy).Error; err != nil {
			return err
		}
		if legacy != 0 {
			return ErrConflict
		}

		opening = EmployeeOpening{EmployeeBasics: input.EmployeeBasics, State: openingPending}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&opening).Error; err != nil {
			return err
		}
		if err := lock(tx).First(&opening, "id = ?", input.ID).Error; err != nil {
			return err
		}
		if opening.EmployeeBasics != input.EmployeeBasics {
			return ErrConflict
		}
		return nil
	})
	if err != nil {
		return EmployeeOpening{}, err
	}
	return opening, nil
}

func (s Service) bindEmployeeOpening(db *gorm.DB, opening EmployeeOpening, profile system.CustomerEmployeeIdentity) (EmployeeOpening, error) {
	issuer, err := canonicalHTTPS(profile.Issuer)
	if err != nil || issuer.String() != profile.Issuer || len(profile.Issuer) > 255 ||
		s.Issuer != "" && s.Issuer != profile.Issuer || !textField(&profile.Subject, 191) {
		return opening, ErrUnavailable
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := lock(tx).First(&opening, "id = ?", opening.ID).Error; err != nil {
			return err
		}
		if opening.Subject != "" {
			if opening.Issuer != profile.Issuer || opening.Subject != profile.Subject {
				return ErrConflict
			}
			return nil
		}
		if err := system.ReserveCustomerEmployeeIdentity(tx, profile.Issuer, profile.Subject); err != nil {
			return err
		}
		person := Person{ID: opening.ID, Name: opening.displayName(),
			Kind: Employee, TenantID: opening.TenantID, Issuer: profile.Issuer, Subject: profile.Subject}
		if err := tx.Create(&person).Error; err != nil {
			return err
		}
		return tx.Model(&opening).Updates(map[string]any{"issuer": profile.Issuer, "subject": profile.Subject}).Error
	})
	return opening, err
}

func employeeOpeningFailed(db *gorm.DB, opening EmployeeOpening, failure error) (EmployeeOpening, error) {
	if err := db.Model(&EmployeeOpening{}).Where("id = ? AND state <> ?", opening.ID, openingReady).
		Update("state", openingFailed).Error; err != nil {
		return EmployeeOpening{}, err
	}
	if err := db.First(&opening, "id = ?", opening.ID).Error; err != nil {
		return EmployeeOpening{}, err
	}
	if opening.State == openingReady {
		opening.Recovered = true
		return opening, nil
	}
	opening.NeedsPassword = opening.Subject == ""
	return opening, failure
}

func bumpEmployeeSite(tx *gorm.DB, tenantID string) error {
	return tx.Model(&Site{}).Where("tenant_id = ?", tenantID).Update("version", gorm.Expr("version + 1")).Error
}

func (s Service) ResetEmployeePassword(ctx context.Context, actor uint, input EmployeePasswordResetInput, directory employeeDirectory) error {
	if !idOK(input.PersonID) || !idOK(input.TenantID) {
		return ErrInvalid
	}
	if !validEmployeePassword(input.Password) {
		return errEmployeePassword
	}
	db := s.DB.WithContext(ctx)
	var version uint64
	err := db.Transaction(func(tx *gorm.DB) error {
		person, err := personByID(lock(tx), input.PersonID)
		if err != nil {
			return err
		}
		if person.Kind != Employee || person.TenantID != input.TenantID || !person.Active ||
			person.AdminUserID != nil || s.Issuer != "" && person.Issuer != s.Issuer {
			return ErrDenied
		}
		var site Site
		err = tx.Select("employee_session_revocation", "observed_at", "healthy").First(&site, "tenant_id = ?", person.TenantID).Error
		if err == nil && (!site.EmployeeSessionRevocation || !siteFresh(site, time.Now())) {
			return errEmployeeSiteUpgrade
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := system.ReserveCustomerEmployeeIdentity(tx, person.Issuer, person.Subject); err != nil {
			return err
		}
		version = person.SessionVersion
		if person.PasswordResetPending {
			return nil
		}
		version++
		if err := tx.Model(&person).Updates(map[string]any{"password_reset_pending": true, "session_version": version}).Error; err != nil {
			return err
		}
		if err := bumpEmployeeSite(tx, person.TenantID); err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "person.reset-begin", TenantID: person.TenantID, PersonID: person.ID})
	})
	if err != nil {
		return err
	}

	return db.Transaction(func(tx *gorm.DB) error {
		person, err := personByID(lock(tx), input.PersonID)
		if err != nil {
			return err
		}
		if !person.Active || !person.PasswordResetPending || person.SessionVersion != version {
			return ErrConflict
		}
		// Claim the reset before changing external credentials. SQLite does not
		// implement SELECT FOR UPDATE; a failed provider call rolls back the claim.
		claim := tx.Model(&Person{}).Where("id = ? AND active = ? AND password_reset_pending = ? AND session_version = ?",
			person.ID, true, true, version).Update("password_reset_pending", false)
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected != 1 {
			return ErrConflict
		}
		if err := directory.ResetCustomerEmployeePassword(ctx, tx, person.Issuer, person.Subject, input.Password); err != nil {
			return err
		}
		if err := bumpEmployeeSite(tx, person.TenantID); err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "person.reset-password", TenantID: person.TenantID, PersonID: person.ID})
	})
}
