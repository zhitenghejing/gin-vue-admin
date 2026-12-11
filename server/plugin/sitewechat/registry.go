package sitewechat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrBinding = errors.New("渠道绑定无效或已过期")

type Registry struct{ DB *gorm.DB }

type binding struct {
	Channel   string `gorm:"size:8;primaryKey;uniqueIndex:site_wechat_person"`
	AppID     string `gorm:"size:80;primaryKey;uniqueIndex:site_wechat_person"`
	OpenID    string `gorm:"size:128;primaryKey"`
	PersonID  string `gorm:"size:36;not null;uniqueIndex:site_wechat_person"`
	CreatedAt time.Time
}

func (binding) TableName() string { return "site_wechat_bindings" }

type bindingCode struct {
	Digest    string    `gorm:"size:64;primaryKey"`
	PersonID  string    `gorm:"size:36;not null"`
	Channel   string    `gorm:"size:8;not null"`
	AppID     string    `gorm:"size:80;not null"`
	ExpiresAt time.Time `gorm:"index;not null"`
}

func (bindingCode) TableName() string { return "site_wechat_binding_codes" }

type alertReference struct {
	Digest    string `gorm:"size:64;primaryKey"`
	PersonID  string `gorm:"size:36;not null"`
	SiteID    string `gorm:"size:36;not null"`
	AlertID   int64
	ExpiresAt time.Time `gorm:"index;not null"`
}

func (alertReference) TableName() string { return "site_wechat_alert_references" }

type miniSession struct {
	Digest        string    `gorm:"size:64;primaryKey"`
	AppID         string    `gorm:"size:80;not null;index:site_wechat_session_identity"`
	OpenID        string    `gorm:"size:128;not null;index:site_wechat_session_identity"`
	Issuer        string    `gorm:"size:255"`
	Subject       string    `gorm:"size:191"`
	CredentialTag string    `gorm:"size:64"`
	PersonID      string    `gorm:"size:36"`
	SSO           bool      `gorm:"not null;default:false"`
	PersonVersion uint64    `gorm:"not null;default:0"`
	ExpiresAt     time.Time `gorm:"index;not null"`
}

func (miniSession) TableName() string { return "site_wechat_sessions" }

type browserFlow struct {
	Digest         string    `gorm:"size:64;primaryKey"`
	Browser        string    `gorm:"size:64;not null"`
	Nonce          string    `gorm:"size:64"`
	Verifier       string    `gorm:"size:128"`
	Channel        string    `gorm:"size:8;not null"`
	AppID          string    `gorm:"size:80;not null"`
	PersonID       string    `gorm:"size:36"`
	LoginChallenge string    `gorm:"size:64"`
	ExpiresAt      time.Time `gorm:"index;not null"`
}

func (browserFlow) TableName() string { return "site_wechat_browser_flows" }

func (r Registry) Migrate() error {
	return r.DB.AutoMigrate(&binding{}, &bindingCode{}, &alertReference{}, &miniSession{}, &browserFlow{}, &miniLoginChallenge{}, &miniIdentityBinding{})
}

func secret() (string, error) {
	var bytes [32]byte
	_, err := rand.Read(bytes[:])
	return base64.RawURLEncoding.EncodeToString(bytes[:]), err
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (r Registry) Lookup(ctx context.Context, channel, appID, openID string) (string, error) {
	var value binding
	err := r.DB.WithContext(ctx).First(&value, "channel = ? AND app_id = ? AND open_id = ?", channel, appID, openID).Error
	return value.PersonID, err
}

func (r Registry) LookupPerson(ctx context.Context, channel, appID, personID string) (string, error) {
	var value binding
	err := r.DB.WithContext(ctx).First(&value, "channel = ? AND app_id = ? AND person_id = ?", channel, appID, personID).Error
	return value.OpenID, err
}

func (r Registry) CreateCode(ctx context.Context, personID, channel, appID string) (string, error) {
	if (channel != sitecontrol.Mobile && channel != sitecontrol.Notify) || appID == "" || len(appID) > 80 {
		return "", ErrBinding
	}
	if _, err := activePerson(r.DB.WithContext(ctx), personID); err != nil {
		return "", err
	}
	code, err := secret()
	if err != nil {
		return "", err
	}
	row := bindingCode{Digest: digest(code), PersonID: personID, Channel: channel, AppID: appID, ExpiresAt: time.Now().UTC().Add(5 * time.Minute)}
	if err := r.DB.WithContext(ctx).Create(&row).Error; err != nil {
		return "", err
	}
	return code, nil
}

func (r Registry) Redeem(ctx context.Context, code, channel, appID, openID string) (string, error) {
	if len(code) != 43 || openID == "" || len(openID) > 128 {
		return "", ErrBinding
	}
	var personID string
	err := r.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var pending bindingCode
		now := time.Now().UTC()
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&pending, "digest = ? AND channel = ? AND app_id = ? AND expires_at > ?", digest(code), channel, appID, now).Error; err != nil {
			return ErrBinding
		}
		if _, err := activePerson(tx, pending.PersonID); err != nil {
			return ErrBinding
		}
		result := tx.Where("digest = ? AND expires_at > ?", pending.Digest, now).Delete(&bindingCode{})
		if result.Error != nil || result.RowsAffected != 1 {
			return ErrBinding
		}
		item := binding{Channel: channel, AppID: appID, OpenID: openID, PersonID: pending.PersonID}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&item).Error; err != nil {
			return err
		}
		var check binding
		if err := tx.First(&check, "channel = ? AND app_id = ? AND open_id = ?", channel, appID, openID).Error; err != nil ||
			check.PersonID != pending.PersonID {
			return ErrBinding
		}
		personID = pending.PersonID
		return nil
	})
	return personID, err
}

func (r Registry) Revoke(ctx context.Context, channel, appID, openID string) error {
	return r.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var link binding
		err := tx.First(&link, "channel = ? AND app_id = ? AND open_id = ?", channel, appID, openID).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := tx.Delete(&binding{}, "channel = ? AND app_id = ? AND open_id = ?", channel, appID, openID).Error; err != nil {
			return err
		}
		if link.PersonID != "" {
			if err := tx.Delete(&bindingCode{}, "channel = ? AND app_id = ? AND person_id = ?", channel, appID, link.PersonID).Error; err != nil {
				return err
			}
		}
		if channel == sitecontrol.Mobile {
			return tx.Delete(&miniSession{}, "app_id = ? AND open_id = ?", appID, openID).Error
		}
		return nil
	})
}

func (r Registry) CreateAlertReference(ctx context.Context, siteID, personID string, alertID int64, expires time.Time) (string, error) {
	now := time.Now().UTC()
	if siteID == "" || personID == "" || alertID <= 0 || !expires.After(now) {
		return "", ErrBinding
	}
	code, err := secret()
	if err != nil {
		return "", err
	}
	expires = expires.UTC()
	if limit := now.Add(time.Hour); expires.After(limit) {
		expires = limit
	}
	err = r.DB.WithContext(ctx).Create(&alertReference{Digest: digest(code), SiteID: siteID, PersonID: personID, AlertID: alertID, ExpiresAt: expires}).Error
	if err != nil {
		return "", err
	}
	return code, nil
}

func activePerson(db *gorm.DB, id string) (sitecontrol.Person, error) {
	var person sitecontrol.Person
	err := db.First(&person, "id = ? AND active = ? AND issuer <> '' AND subject <> ''", id, true).Error
	return person, err
}
