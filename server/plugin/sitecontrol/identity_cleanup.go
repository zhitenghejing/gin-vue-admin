package sitecontrol

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Retain ownership through credential upgrades. The deletion transaction marks
// these rows pending before it removes the last local reference. No provider
// request is made until the transaction, including the VPN changes, commits.
type identityResource struct {
	ID           string `gorm:"primaryKey;size:191"`
	TenantID     string `gorm:"size:36"`
	SiteID       string `gorm:"size:36;index"`
	Issuer       string `gorm:"size:255"`
	Subject      string `gorm:"size:191"`
	Credential   string `gorm:"type:text" json:"-"`
	Registration string `gorm:"type:text" json:"-"`
	ActorID      uint
	Pending      bool `gorm:"index"`
	RetryAt      int64
	Problem      string `gorm:"size:32"`
}

func (identityResource) TableName() string { return "site_control_identity_resources" }

func (s Service) registration(site Site, id, sealed string) func(string) error {
	return func(token string) error {
		return s.DB.Transaction(func(tx *gorm.DB) error {
			_, err := siteByID(lock(tx), site.ID)
			missing := errors.Is(err, gorm.ErrRecordNotFound)
			if err != nil && !missing {
				return err
			}
			row := identityResource{ID: id, SiteID: site.ID, TenantID: site.TenantID, Issuer: s.Issuer, Credential: sealed, Registration: token, Pending: missing}
			return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"registration", "credential"})}).Create(&row).Error
		})
	}
}

func (s Service) rememberClient(tx *gorm.DB, site Site, id, secret string) error {
	if secret == "" {
		return nil
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&identityResource{ID: id, SiteID: site.ID, TenantID: site.TenantID, Issuer: s.Issuer, Credential: secret}).Error
}
func (s Service) rememberNative(tx *gorm.DB, site Site, row nativeOIDCClient) error {
	if row.RemoteSecret == "" {
		// Before dual credentials the same digest used the n9e-native prefix.
		return s.rememberClient(tx, site, strings.Replace(row.clientID(), "n9e-lan-", "n9e-native-", 1), row.Secret)
	}
	if err := s.rememberClient(tx, site, row.clientID(), row.Secret); err != nil {
		return err
	}
	return s.rememberClient(tx, site, row.remoteClientID(), row.RemoteSecret)
}

func (s Service) queueSiteCleanup(tx *gorm.DB, actor uint, sites *gorm.DB) error {
	var rows []Site
	if err := sites.Session(&gorm.Session{}).Select("id", "tenant_id").Find(&rows).Error; err != nil {
		return err
	}
	for _, site := range rows {
		var clients []siteOIDC
		if err := tx.Where("site_id = ?", site.ID).Find(&clients).Error; err != nil {
			return err
		}
		for _, row := range clients {
			if err := s.rememberClient(tx, site, row.nightID(), row.NightSecret); err != nil {
				return err
			}
			if err := s.rememberClient(tx, site, row.gatewayID(), row.GatewaySecret); err != nil {
				return err
			}
		}
		var native []nativeOIDCClient
		if err := tx.Where("site_id = ?", site.ID).Find(&native).Error; err != nil {
			return err
		}
		for _, row := range native {
			if err := s.rememberNative(tx, site, row); err != nil {
				return err
			}
		}
		if err := tx.Model(&identityResource{}).Where("site_id = ?", site.ID).Updates(map[string]any{"pending": true, "actor_id": actor}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s Service) queueEmployees(tx *gorm.DB, actor uint, tenantID, personID string) error {
	if personID == "" {
		var busy int64
		if err := tx.Model(&EmployeeOpening{}).Where("tenant_id = ? AND state = ?", tenantID, openingPending).Count(&busy).Error; err != nil {
			return err
		}
		if busy > 0 {
			return errEmployeeBusy
		}
	}
	var people []Person
	q := lock(tx).Where("tenant_id = ? AND kind = ?", tenantID, Employee)
	if personID != "" {
		q = q.Where("id = ?", personID)
	}
	if err := q.Find(&people).Error; err != nil {
		return err
	}
	for _, p := range people {
		if p.PasswordResetPending {
			return errEmployeeBusy
		}
		if p.Issuer == "" || p.Subject == "" {
			continue
		}
		if err := system.RemoveIdentityMiniLinks(tx, p.Issuer, p.Subject); err != nil {
			return err
		}
		// Only the original, completed opening can authorize directory deletion.
		// External identities, invitations and locally linked users have no such row.
		var opening EmployeeOpening
		err := tx.Where("id = ? AND tenant_id = ?", p.ID, tenantID).First(&opening).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if opening.State != openingReady {
			return errEmployeeBusy
		}
		if opening.Issuer != p.Issuer || opening.Subject != p.Subject || p.Issuer != s.Issuer || p.AdminUserID != nil {
			continue
		}
		job := identityResource{ID: p.ID, TenantID: tenantID, Issuer: p.Issuer, Subject: p.Subject, ActorID: actor, Pending: true}
		if err := tx.Create(&job).Error; err != nil {
			return err
		}
	}
	return nil
}

type removalDirectory interface {
	RemoveSiteClient(context.Context, string, string, string, string) error
	RemoveCustomerEmployee(context.Context, string, string, string) error
}

func (s Service) cleanResource(ctx context.Context, d removalDirectory, r identityResource) error {
	if r.Issuer != s.Issuer || s.Issuer == "" {
		return system.ErrCustomerIdentityConflict
	}
	var n int64
	if !r.Pending {
		return system.ErrCustomerIdentityConflict
	}
	if r.SiteID != "" {
		if err := s.DB.WithContext(ctx).Model(&Site{}).Where("id = ?", r.SiteID).Count(&n).Error; err != nil {
			return err
		}
		valid := r.ID == "gva-site-gateway-"+r.SiteID || r.ID == "n9e-site-"+r.SiteID
		for _, prefix := range []string{"n9e-native-", "n9e-lan-", "n9e-remote-"} {
			if suffix, ok := strings.CutPrefix(r.ID, prefix+r.SiteID+"-"); ok && len(suffix) == 16 {
				_, err := hex.DecodeString(suffix)
				valid = err == nil
			}
		}
		if n != 0 || !idOK(r.SiteID) || !valid {
			return system.ErrSiteClientConflict
		}
		return d.RemoveSiteClient(ctx, r.Issuer, r.ID, r.Credential, r.Registration)
	}
	if err := s.DB.WithContext(ctx).Model(&Person{}).Where("id = ? OR (issuer = ? AND subject = ?)", r.ID, r.Issuer, r.Subject).Count(&n).Error; err != nil {
		return err
	}
	if n != 0 || !idOK(r.ID) {
		return system.ErrCustomerIdentityConflict
	}
	return d.RemoveCustomerEmployee(ctx, r.Issuer, r.Subject, r.ID)
}

// Claim with a lease so a restart or a failed response can be retried safely.
func (s Service) cleanPending(d removalDirectory) error {
	var jobs []identityResource
	if err := s.DB.Where("pending = ? AND retry_at <= ?", true, time.Now().Unix()).Order("retry_at, id").Limit(32).Find(&jobs).Error; err != nil {
		return err
	}
	for _, r := range jobs {
		lease := time.Now().Add(2 * time.Minute).Unix()
		claim := s.DB.Model(&identityResource{}).Where("id = ? AND pending = ? AND retry_at = ?", r.ID, true, r.RetryAt).Update("retry_at", lease)
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected == 0 {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		err := s.cleanResource(ctx, d, r)
		cancel()
		var problem string
		switch {
		case err == nil:
		case errors.Is(err, system.ErrCustomerIdentityConflict), errors.Is(err, system.ErrSiteClientConflict):
			problem = "ownership"
		case errors.Is(err, system.ErrRemovalPermission):
			problem = "permission"
		default:
			problem = "unavailable"
		}
		if err := s.DB.Transaction(func(tx *gorm.DB) error {
			q := tx.Where("id = ? AND retry_at = ?", r.ID, lease)
			action := "keycloak.removed"
			if problem != "" {
				if err := q.Model(&identityResource{}).Update("problem", problem).Error; err != nil {
					return err
				}
				if r.Problem == problem {
					return nil
				}
				action = "keycloak." + problem
			} else if err := q.Delete(&identityResource{}).Error; err != nil {
				return err
			}
			audit := Audit{ActorID: r.ActorID, SiteID: r.SiteID, TenantID: r.TenantID, Action: action}
			if r.SiteID == "" {
				audit.PersonID = r.ID
			}
			return recordAudit(tx, audit)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s Service) startCleanup() chan struct{} {
	wake := make(chan struct{}, 1)
	go func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			runtime, err := (&system.IdentityService{}).Runtime()
			if err == nil {
				err = s.cleanPending(runtime)
			}
			if err != nil {
				zap.L().Warn("Keycloak removal worker unavailable")
			}
			select {
			case <-tick.C:
			case <-wake:
			}
		}
	}()
	return wake
}

func (a API) removalResult(c *gin.Context, err error) {
	if err == nil {
		select {
		case a.cleanupWake <- struct{}{}:
		default:
		}
	}
	writeResult(c, nil, err)
}
