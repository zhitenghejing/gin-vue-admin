package sitewechat

import (
	"context"
	"errors"
	"strconv"
	"time"

	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type userBindingQuery struct {
	UserIDs []uint `json:"userIds"`
}

type userBinding struct {
	UserID  uint   `json:"userId"`
	Method  string `json:"method"`
	Version string `json:"version"`
}

func userReference(id uint) string { return "user:" + strconv.FormatUint(uint64(id), 10) }

// Administrative identities do not require a site personnel record. Match the
// identity provider's subject, or the explicitly configured local user's UUID.
func (e endpoint) userBindings(ctx context.Context, ids []uint) ([]userBinding, error) {
	db := e.registry.DB.WithContext(ctx)
	type userLink struct {
		UserID uint
		Link   miniIdentityBinding `gorm:"embedded"`
	}
	query := func() *gorm.DB {
		return db.Model(&model.SysUser{}).
			Select("sys_users.id AS user_id, b.app_id, b.open_id, b.issuer, b.subject, b.created_at").
			Where("sys_users.id IN ? AND b.app_id = ?", ids, e.config.MiniAppID)
	}
	var links []userLink
	err := query().
		Joins("JOIN identity_accounts AS i ON i.admin_user_id = sys_users.id AND i.deleted_at IS NULL AND i.customer_employee = ?", false).
		Joins("JOIN site_wechat_mini_bindings AS b ON b.issuer = i.issuer AND b.subject = i.subject").
		Where("i.issuer = ?", e.config.Issuer).Scan(&links).Error
	if err != nil {
		return nil, err
	}
	rows := make([]userBinding, 0, len(links))
	for _, row := range links {
		rows = append(rows, userBinding{UserID: row.UserID, Method: "sso", Version: bindingVersion(userReference(row.UserID), row.Link)})
	}
	if id := e.config.LocalUserID; id != uuid.Nil {
		var localLinks []userLink
		err = query().Joins("JOIN site_wechat_mini_bindings AS b ON b.issuer = ? AND b.subject = ?", e.localIssuer(), id.String()).
			Where("sys_users.uuid = ?", id).Scan(&localLinks).Error
		if err != nil {
			return nil, err
		}
		for _, row := range localLinks {
			rows = append(rows, userBinding{UserID: row.UserID, Method: "local", Version: bindingVersion(userReference(row.UserID), row.Link)})
		}
	}
	return rows, nil
}

func (e endpoint) unlinkUser(ctx context.Context, actor, role uint, input userBinding) error {
	if actor == 0 || input.UserID == 0 || input.Version == "" {
		return ErrBinding
	}
	err := e.registry.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lock := clause.Locking{Strength: "UPDATE"}
		var user model.SysUser
		if err := tx.Clauses(lock).Select("id", "uuid", "authority_id").Preload("Authorities").First(&user, input.UserID).Error; err != nil {
			return err
		}
		if err := system.AuthorityServiceApp.CheckAuthorityIDAuth(role, user.AuthorityId); err != nil {
			return sitecontrol.ErrDenied
		}
		for _, assigned := range user.Authorities {
			if err := system.AuthorityServiceApp.CheckAuthorityIDAuth(role, assigned.AuthorityId); err != nil {
				return sitecontrol.ErrDenied
			}
		}
		var issuer, subject string
		switch input.Method {
		case "sso":
			var account model.IdentityAccount
			if err := tx.Clauses(lock).First(&account, "admin_user_id = ? AND issuer = ? AND customer_employee = ?", user.ID, e.config.Issuer, false).Error; err != nil {
				return err
			}
			issuer, subject = account.Issuer, account.Subject
		case "local":
			if user.UUID == uuid.Nil || user.UUID != e.config.LocalUserID {
				return ErrBinding
			}
			issuer, subject = e.localIssuer(), user.UUID.String()
		default:
			return ErrBinding
		}
		var link miniIdentityBinding
		if err := tx.Clauses(lock).First(&link, "app_id = ? AND issuer = ? AND subject = ?", e.config.MiniAppID, issuer, subject).Error; err != nil {
			return err
		}
		if input.Version != bindingVersion(userReference(user.ID), link) {
			return ErrBinding
		}
		if err := removeMiniIdentity(tx, link.AppID, link.Issuer, link.Subject); err != nil {
			return err
		}
		return tx.Create(&sitecontrol.Audit{ID: uuid.NewString(), At: time.Now().UTC(), ActorID: actor, Action: "wechat.unlink.user", RequestID: userReference(user.ID)}).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrBinding
	}
	return err
}
