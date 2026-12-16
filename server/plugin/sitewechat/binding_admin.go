package sitewechat

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type employeeBinding struct {
	PersonID string `json:"personId"`
	Version  string `json:"version"`
}

type bindingUnlinkInput struct {
	TenantID string `json:"tenantId"`
	PersonID string `json:"personId"`
	Version  string `json:"version"`
}

// A stale confirmation must not remove a replacement link, even to the same WeChat account.
func bindingVersion(personID string, link miniIdentityBinding) string {
	return digest(strings.Join([]string{personID, link.AppID, link.Issuer, link.Subject, link.OpenID, link.CreatedAt.UTC().Format(time.RFC3339Nano)}, "\x00"))
}

func (e endpoint) employeeBindings(ctx context.Context) ([]employeeBinding, error) {
	// The general channel history is capped at 300 rows. Here absence means unbound.
	var links []struct {
		PersonID string
		Link     miniIdentityBinding `gorm:"embedded"`
	}
	err := e.registry.DB.WithContext(ctx).Table("site_wechat_mini_bindings AS b").
		Select("p.id AS person_id, b.app_id, b.open_id, b.issuer, b.subject, b.created_at").
		Joins("JOIN site_control_people AS p ON p.issuer = b.issuer AND p.subject = b.subject").
		Where("p.kind = ? AND b.app_id = ? AND b.issuer IN (?, ?)", sitecontrol.Employee, e.config.MiniAppID, e.config.Issuer, e.localIssuer()).
		Scan(&links).Error
	if err != nil {
		return nil, err
	}
	rows := make([]employeeBinding, 0, len(links))
	for _, link := range links {
		rows = append(rows, employeeBinding{PersonID: link.PersonID, Version: bindingVersion(link.PersonID, link.Link)})
	}
	return rows, nil
}

func (e endpoint) unlinkEmployee(ctx context.Context, actor uint, input bindingUnlinkInput) error {
	if actor == 0 || input.TenantID == "" || input.PersonID == "" || input.Version == "" {
		return ErrBinding
	}
	err := e.registry.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lock := clause.Locking{Strength: "UPDATE"}
		var person sitecontrol.Person
		if err := tx.Clauses(lock).First(&person, "id = ? AND tenant_id = ? AND kind = ? AND issuer IN (?, ?)", input.PersonID, input.TenantID, sitecontrol.Employee, e.config.Issuer, e.localIssuer()).Error; err != nil {
			return err
		}
		var link miniIdentityBinding
		if err := tx.Clauses(lock).First(&link, "app_id = ? AND issuer = ? AND subject = ?", e.config.MiniAppID, person.Issuer, person.Subject).Error; err != nil {
			return err
		}
		if input.Version != bindingVersion(person.ID, link) {
			return ErrBinding
		}
		if err := removeMiniIdentity(tx, link.AppID, link.Issuer, link.Subject); err != nil {
			return err
		}
		return tx.Create(&sitecontrol.Audit{ID: uuid.NewString(), At: time.Now().UTC(), ActorID: actor,
			TenantID: person.TenantID, PersonID: person.ID, Action: "wechat.unlink.mobile"}).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrBinding
	}
	return err
}
