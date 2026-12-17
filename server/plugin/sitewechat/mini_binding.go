package sitewechat

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type miniIdentityBinding struct {
	AppID     string `gorm:"size:80;primaryKey;uniqueIndex:site_wechat_mini_subject"`
	OpenID    string `gorm:"size:128;primaryKey"`
	Issuer    string `gorm:"size:255;not null;uniqueIndex:site_wechat_mini_subject"`
	Subject   string `gorm:"size:191;not null;uniqueIndex:site_wechat_mini_subject"`
	CreatedAt time.Time
}

func (miniIdentityBinding) TableName() string { return "site_wechat_mini_bindings" }

func (r Registry) migrateMiniBindings(issuer, appID string) error {
	if appID == "" {
		return nil
	}
	return r.DB.Transaction(func(tx *gorm.DB) error {
		var previous []miniIdentityBinding
		err := tx.Table("site_wechat_bindings AS b").
			Select("b.app_id, b.open_id, p.issuer, p.subject, b.created_at").
			Joins("JOIN site_control_people AS p ON p.id = b.person_id").
			Where("b.channel = ? AND b.app_id = ? AND p.issuer = ?", sitecontrol.Mobile, appID, issuer).
			Scan(&previous).Error
		if err != nil || len(previous) == 0 {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&previous, 100).Error; err != nil {
			return err
		}
		// Removing the migrated records prevents a revoked binding from being imported again.
		return tx.Where("channel = ? AND app_id = ? AND open_id IN (?)", sitecontrol.Mobile, appID,
			tx.Model(&miniIdentityBinding{}).Select("open_id").Where("app_id = ? AND issuer = ?", appID, issuer)).
			Delete(&binding{}).Error
	})
}

func (r Registry) linkMiniIdentity(ctx context.Context, session miniSession, openID string) error {
	return r.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockMiniAccountSession(tx, session); err != nil {
			return err
		}
		row := miniIdentityBinding{AppID: session.AppID, OpenID: openID, Issuer: session.Issuer, Subject: session.Subject}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
			return err
		}
		var saved miniIdentityBinding
		err := tx.First(&saved, "app_id = ? AND open_id = ?", session.AppID, openID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (saved.Issuer != session.Issuer || saved.Subject != session.Subject) {
			return ErrBinding
		}
		return err
	})
}

func lockMiniAccountSession(tx *gorm.DB, session miniSession) error {
	var persisted miniSession
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		First(&persisted, "digest = ? AND app_id = ? AND sso = ? AND expires_at > ?", session.Digest, session.AppID, true, time.Now().UTC()).Error
}

func (r Registry) unlinkMiniIdentity(ctx context.Context, session miniSession) error {
	return r.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockMiniAccountSession(tx, session); err != nil {
			return err
		}
		return removeMiniIdentity(tx, session.AppID, session.Issuer, session.Subject)
	})
}

func removeMiniIdentity(tx *gorm.DB, appID, issuer, subject string) error {
	if err := tx.Delete(&miniIdentityBinding{}, "app_id = ? AND issuer = ? AND subject = ?", appID, issuer, subject).Error; err != nil {
		return err
	}
	return tx.Delete(&miniSession{}, "app_id = ? AND issuer = ? AND subject = ? AND sso = ?", appID, issuer, subject, false).Error
}
