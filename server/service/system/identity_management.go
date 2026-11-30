package system

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CreateManagedAdmin creates the identity first. If local persistence fails, the
// next attempt must explicitly bind the existing identity rather than merge it.
func (r *identityRuntime) CreateManagedAdmin(ctx context.Context, u model.SysUser) (model.SysUser, error) {
	if u.Username == "" || u.AuthorityId == 0 {
		return u, errors.New("账号和角色不能为空")
	}
	if len(u.Password) < 8 {
		return u, errors.New("初始密码至少需要 8 位，且须符合身份中心密码策略")
	}
	remote, err := r.directory.Create(ctx, directoryUser{Username: u.Username, Email: u.Email, FirstName: u.NickName, Enabled: u.Enable == 1, Credentials: []directoryCredential{{Type: "password", Value: u.Password, Temporary: true}}})
	if err != nil {
		return u, err
	}
	u.Password = utils.BcryptHash(secret())
	u.UUID = uuid.New()
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&u).Error; err != nil {
			return err
		}
		key := strconv.FormatUint(uint64(u.ID), 10)
		return tx.Create(&model.IdentityAccount{Issuer: r.cfg.Issuer, Subject: remote.ID, AdminUserID: u.ID, AdminBindingKey: &key}).Error
	})
	if err != nil {
		// Leave an unusable orphan rather than deleting a potentially linked identity.
		remote.Enabled = false
		_ = r.directory.Update(ctx, remote)
		return u, errors.New("本地建档失败，身份中心账号已尝试停用；请核对并显式绑定后重试")
	}
	return u, nil
}

func (r *identityRuntime) adminIdentity(ctx context.Context, userID uint) (model.IdentityAccount, directoryUser, error) {
	var account model.IdentityAccount
	if err := r.db.WithContext(ctx).Where("admin_user_id = ? AND issuer = ?", userID, r.cfg.Issuer).First(&account).Error; err != nil {
		return account, directoryUser{}, errors.New("后台用户尚未绑定统一身份")
	}
	user, err := r.directory.User(ctx, account.Subject)
	// Disabled accounts must remain manageable, but a missing user cannot be replaced.
	if err != nil && (!errors.Is(err, ErrIdentityDenied) || user.ID != account.Subject) {
		return account, user, err
	}
	return account, user, nil
}

func (r *identityRuntime) UpdateManagedAdmin(ctx context.Context, u model.SysUser) error {
	account, remote, err := r.adminIdentity(ctx, u.ID)
	if err != nil {
		return err
	}
	if u.Enable != 1 && u.Enable != 2 {
		return errors.New("账号状态无效")
	}
	remote.FirstName = u.NickName
	if remote.Email != u.Email {
		remote.EmailVerified = false
	}
	remote.Email = u.Email
	remote.Enabled = u.Enable == 1
	if err = r.directory.Update(ctx, remote); err != nil {
		return err
	}
	// Revoke before persisting the local mirror; remote changes are authoritative.
	if !remote.Enabled {
		if err = r.db.WithContext(ctx).Model(&model.AuthSession{}).Where("identity_account_id = ?", account.ID).Update("revoked_at", time.Now()).Error; err != nil {
			return err
		}
	}
	err = r.db.WithContext(ctx).Model(&model.SysUser{}).Where("id = ?", u.ID).Updates(map[string]any{"nick_name": u.NickName, "email": u.Email, "phone": u.Phone, "header_img": u.HeaderImg, "enable": u.Enable}).Error
	if err != nil {
		return err
	}
	if !remote.Enabled {
		return r.directory.EndSessions(ctx, account.Subject)
	}
	return nil
}

func (r *identityRuntime) DeleteManagedAdmin(ctx context.Context, id uint) error {
	account, remote, err := r.adminIdentity(ctx, id)
	if err != nil {
		return err
	}
	remote.Enabled = false
	if err = r.directory.Update(ctx, remote); err != nil {
		return err
	}
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.AuthSession{}).Where("identity_account_id = ?", account.ID).Update("revoked_at", time.Now()).Error; err != nil {
			return err
		}
		if err := tx.Where("sys_user_id = ?", id).Delete(&model.SysUserAuthority{}).Error; err != nil {
			return err
		}
		return tx.Delete(&model.SysUser{}, id).Error
	})
	if err != nil {
		return err
	}
	return r.directory.EndSessions(ctx, account.Subject)
}

// Managed account edits must not write identity-owned attributes through the self-profile endpoint.
func identityEnabled() bool { return global.GVA_CONFIG.Identity.Enabled }

// ProvisionAdmin migrates one explicitly selected business user; it never auto-merges
// an existing Keycloak account with a matching username or email.
func (r *identityRuntime) ProvisionAdmin(ctx context.Context, id uint) error {
	var user model.SysUser
	if err := r.db.WithContext(ctx).First(&user, id).Error; err != nil {
		return err
	}
	var count int64
	if err := r.db.WithContext(ctx).Model(&model.IdentityAccount{}).Where("admin_user_id = ?", id).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return errors.New("账号已绑定统一身份")
	}
	remote, err := r.directory.Create(ctx, directoryUser{Username: user.Username, Email: user.Email, FirstName: user.NickName, Enabled: user.Enable == 1, RequiredActions: []string{"UPDATE_PASSWORD"}})
	if err != nil {
		return err
	}
	key := strconv.FormatUint(uint64(id), 10)
	if err = r.db.WithContext(ctx).Create(&model.IdentityAccount{Issuer: r.cfg.Issuer, Subject: remote.ID, AdminUserID: id, AdminBindingKey: &key}).Error; err != nil {
		remote.Enabled = false
		_ = r.directory.Update(ctx, remote)
		return errors.New("身份关联失败，请核对身份中心账号后显式绑定")
	}
	return nil
}

func (r *identityRuntime) Migrate(ctx context.Context) error {
	return r.db.WithContext(ctx).AutoMigrate(&model.IdentityAccount{}, &model.ConsoleAdmission{}, &model.AuthSession{}, &model.AuthRefreshGrant{}, &model.OIDCLoginTransaction{}, &model.OIDCLogoutEvent{}, &model.IdentityRateBucket{})
}

func (r *identityRuntime) syncIdentityProfile(ctx context.Context, id uint, remote directoryUser) error {
	if id == 0 {
		return ErrIdentityDenied
	}
	name := remote.FirstName
	if name == "" {
		name = remote.Username
	}
	enabled := 2
	if remote.Enabled {
		enabled = 1
	}
	return r.db.WithContext(ctx).Model(&model.SysUser{}).Where("id = ?", id).Updates(map[string]any{"nick_name": name, "email": remote.Email, "enable": enabled}).Error
}

// RebindIssuer handles a deliberate hostname change of the same Keycloak realm.
// Every subject must still exist at the new issuer; accounts are never merged.
func (r *identityRuntime) RebindIssuer(ctx context.Context, previous string) error {
	oldURL, err := url.Parse(previous)
	if err != nil {
		return ErrIdentityDenied
	}
	newURL, err := url.Parse(r.cfg.Issuer)
	if err != nil {
		return ErrIdentityDenied
	}
	oldParts := strings.SplitN(strings.TrimRight(oldURL.Path, "/"), "/realms/", 2)
	newParts := strings.SplitN(strings.TrimRight(newURL.Path, "/"), "/realms/", 2)
	if err != nil || len(oldParts) != 2 || len(newParts) != 2 || oldParts[1] != newParts[1] || oldParts[1] == "" || strings.Contains(oldParts[1], "/") || previous == r.cfg.Issuer {
		return ErrIdentityDenied
	}
	var accounts []model.IdentityAccount
	if err = r.db.WithContext(ctx).Where("issuer = ?", previous).Find(&accounts).Error; err != nil {
		return err
	}
	ids := make([]uint, 0, len(accounts))
	for _, account := range accounts {
		user, err := r.directory.User(ctx, account.Subject)
		if err != nil && !errors.Is(err, ErrIdentityDenied) {
			return err
		}
		if user.ID != account.Subject {
			return ErrIdentityDenied
		}
		ids = append(ids, account.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.AuthSession{}).Where("identity_account_id IN ?", ids).Update("revoked_at", time.Now()).Error; err != nil {
			return err
		}
		return tx.Model(&model.IdentityAccount{}).Where("id IN ? AND issuer = ?", ids, previous).Update("issuer", r.cfg.Issuer).Error
	})
}
