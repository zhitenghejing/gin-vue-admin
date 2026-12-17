package system

import (
	"context"
	"errors"
	"strconv"
	"strings"

	gormadapter "github.com/casbin/gorm-adapter/v3"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrIdentityNotEnrolled = errors.New("该账号尚未开通平台访问，请联系管理员")
var ErrIdentityDefaultRole = errors.New("新用户默认角色未配置，请联系管理员")

const identityWelcomeRoute = "identityWelcome"

// ensureAdminAccount is called only after OIDC and enabled-state verification.
// The unique identity row serializes first-login creation across server replicas.
func (r *identityRuntime) ensureAdminAccount(ctx context.Context, remote directoryUser) (model.IdentityAccount, error) {
	var account model.IdentityAccount
	if remote.ID == "" || len(remote.ID) > 191 || !remote.Enabled {
		return account, ErrIdentityDenied
	}
	if _, customer := remote.Attributes[customerBusinessIDAttribute]; customer {
		return account, ErrIdentityDenied
	}
	err := r.db.WithContext(ctx).Where("issuer = ? AND subject = ?", r.cfg.Issuer, remote.ID).First(&account).Error
	if err == nil && (account.CustomerEmployee || account.AdminDetached) {
		return model.IdentityAccount{}, ErrIdentityDenied
	}
	if err == nil && account.AdminUserID != 0 {
		return account, companyIdentityNotInCustomerRoster(r.db.WithContext(ctx), r.cfg.Issuer, remote.ID)
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return account, err
	}
	if !r.cfg.AutoProvision {
		return account, ErrIdentityNotEnrolled
	}
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		candidate := model.IdentityAccount{Issuer: r.cfg.Issuer, Subject: remote.ID}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("issuer = ? AND subject = ?", r.cfg.Issuer, remote.ID).First(&account).Error; err != nil {
			return err
		}
		if account.CustomerEmployee || account.AdminDetached {
			return ErrIdentityDenied
		}
		if err := companyIdentityNotInCustomerRoster(tx, r.cfg.Issuer, remote.ID); err != nil {
			return err
		}
		if account.AdminUserID != 0 {
			return nil
		}
		var role model.SysAuthority
		if r.cfg.DefaultAuthorityID == 0 {
			return ErrIdentityDefaultRole
		}
		if err := tx.First(&role, "authority_id = ?", r.cfg.DefaultAuthorityID).Error; err != nil || role.DeletedAt != nil {
			return ErrIdentityDefaultRole
		}
		// Do not create accounts pointing at an empty/inaccessible landing page.
		var menu model.SysBaseMenu
		if err := tx.Joins("JOIN sys_authority_menus AS role_menu ON role_menu.sys_base_menu_id = sys_base_menus.id").Where("role_menu.sys_authority_authority_id = ? AND sys_base_menus.name = ?", role.AuthorityId, role.DefaultRouter).First(&menu).Error; err != nil {
			return ErrIdentityDefaultRole
		}
		username := strings.TrimSpace(remote.Username)
		if username == "" {
			username = "keycloak_" + digest(r.cfg.Issuer + "\x00" + remote.ID)[:20]
		}
		if len([]rune(username)) > 160 {
			username = string([]rune(username)[:160])
		}
		var occupied int64
		if err := tx.Unscoped().Model(&model.SysUser{}).Where("username = ?", username).Count(&occupied).Error; err != nil {
			return err
		}
		if occupied > 0 {
			username = username + "_" + digest(r.cfg.Issuer + "\x00" + remote.ID)[:16]
		}
		name := remote.FirstName
		if name == "" {
			name = remote.Username
		}
		if name == "" {
			name = username
		}
		user := model.SysUser{UUID: uuid.New(), Username: username, Password: utils.BcryptHash(secret()), NickName: name, Email: remote.Email, Enable: 1, AuthorityId: role.AuthorityId}
		if err := tx.Omit("Authority", "Authorities").Create(&user).Error; err != nil {
			return err
		}
		if err := tx.Create(&model.SysUserAuthority{SysUserId: user.ID, SysAuthorityAuthorityId: role.AuthorityId}).Error; err != nil {
			return err
		}
		key := strconv.FormatUint(uint64(user.ID), 10)
		update := tx.Model(&account).Where("admin_user_id = 0 AND customer_employee = ?", false).
			Updates(map[string]any{"admin_user_id": user.ID, "admin_binding_key": key})
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected != 1 {
			return ErrIdentityDenied
		}
		account.AdminUserID = user.ID
		account.AdminBindingKey = &key
		return nil
	})
	return account, err
}

// InitLoginRole installs an explicit least-privilege role. It never copies 888's permissions.
func (r *identityRuntime) InitLoginRole(ctx context.Context) error {
	if r.cfg.DefaultAuthorityID == 0 {
		return ErrIdentityDefaultRole
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var role model.SysAuthority
		err := tx.First(&role, "authority_id = ?", r.cfg.DefaultAuthorityID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			zero := uint(0)
			role = model.SysAuthority{AuthorityId: r.cfg.DefaultAuthorityID, AuthorityName: "统一登录用户", ParentId: &zero, DefaultRouter: identityWelcomeRoute}
			if err = tx.Create(&role).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if role.AuthorityName != "统一登录用户" || role.DefaultRouter != identityWelcomeRoute {
			return errors.New("默认角色 ID 已被其他角色占用，请配置独立角色 ID")
		}
		var menu model.SysBaseMenu
		err = tx.Where("name = ?", identityWelcomeRoute).First(&menu).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			menu = model.SysBaseMenu{Name: identityWelcomeRoute, Path: "identity-welcome", Component: "view/identity/welcome.vue", Meta: model.Meta{Title: "欢迎", Icon: "user"}}
			if err = tx.Create(&menu).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if menu.Component != "view/identity/welcome.vue" || menu.ParentId != 0 {
			return errors.New("欢迎页路由名称被占用")
		}
		link := model.SysAuthorityMenu{MenuId: strconv.FormatUint(uint64(menu.ID), 10), AuthorityId: strconv.FormatUint(uint64(role.AuthorityId), 10)}
		if err = tx.Where("sys_base_menu_id = ? AND sys_authority_authority_id = ?", menu.ID, role.AuthorityId).FirstOrCreate(&link).Error; err != nil {
			return err
		}
		for _, permission := range [][2]string{{"/user/getUserInfo", "GET"}, {"/menu/getMenu", "POST"}, {"/user/setUserAuthority", "POST"}} {
			rule := gormadapter.CasbinRule{Ptype: "p", V0: strconv.FormatUint(uint64(role.AuthorityId), 10), V1: permission[0], V2: permission[1]}
			if err = tx.Where("ptype = ? AND v0 = ? AND v1 = ? AND v2 = ?", rule.Ptype, rule.V0, rule.V1, rule.V2).FirstOrCreate(&rule).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
