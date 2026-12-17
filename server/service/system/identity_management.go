package system

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var revokeManagedAdminGrants func(tx *gorm.DB, actor, userID uint) error

var ErrManagedAdminDisablePending = errors.New("本地账号和站点访问已停用，身份中心同步失败，请重试")

// RegisterManagedAdminGrantRevoker connects the optional site control plugin to
// account administration. The plugin registers its revoker during startup.
func RegisterManagedAdminGrantRevoker(revoke func(tx *gorm.DB, actor, userID uint) error) {
	revokeManagedAdminGrants = revoke
}

func lockManagedAdmin(tx *gorm.DB, userID uint) (model.SysUser, error) {
	var user model.SysUser
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "enable", "deleted_at", "nick_name", "email", "uuid").First(&user, userID).Error
	return user, err
}

func revokeManagedAdminAccess(tx *gorm.DB, actor, userID, accountID uint) error {
	if err := tx.Model(&model.AuthSession{}).Where("identity_account_id = ? AND revoked_at IS NULL", accountID).Update("revoked_at", time.Now()).Error; err != nil {
		return err
	}
	if revokeManagedAdminGrants != nil {
		return revokeManagedAdminGrants(tx, actor, userID)
	}
	return nil
}

type ManagedAdminOptions struct {
	FirstName        string
	LastName         string
	ConsoleAdmission bool
}

var ErrManagedAdminName = errors.New("请同时填写姓和名，每项最多 120 个字符")

func checkLocalUsername(db *gorm.DB, username string) error {
	// Compare in Go so legacy names have the same Unicode and whitespace rules
	// on every supported application database.
	rows, err := db.Model(&model.SysUser{}).Select("username").Where("username IS NOT NULL").Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var existing string
		if err := rows.Scan(&existing); err != nil {
			return err
		}
		if strings.ToLower(strings.TrimSpace(existing)) == username {
			return ErrIdentityUsernameTaken
		}
	}
	return rows.Err()
}

// CreateManagedAdmin creates the identity first. If local persistence fails, the
// next attempt must explicitly bind the existing identity rather than merge it.
func (r *identityRuntime) CreateManagedAdmin(ctx context.Context, u model.SysUser, options ManagedAdminOptions) (model.SysUser, error) {
	u.Username = strings.ToLower(strings.TrimSpace(u.Username))
	if u.Username == "" || u.AuthorityId == 0 {
		return u, errors.New("账号和角色不能为空")
	}
	if len(u.Password) < 8 {
		return u, errors.New("初始密码至少需要 8 位，且须符合身份中心密码策略")
	}
	if options.ConsoleAdmission && !r.cfg.RequireCompanyAdmission {
		return u, ErrIdentityDenied
	}
	first, last := strings.TrimSpace(options.FirstName), strings.TrimSpace(options.LastName)
	localNickname := first != "" || last != ""
	if localNickname {
		if first == "" || last == "" || utf8.RuneCountInString(first) > 120 || utf8.RuneCountInString(last) > 120 {
			return u, ErrManagedAdminName
		}
	} else {
		first = u.NickName
	}
	db := r.db.WithContext(ctx)
	if err := checkLocalUsername(db, u.Username); err != nil {
		return u, err
	}
	remote, err := r.directory.Create(ctx, directoryUser{
		Username: u.Username, Email: u.Email, FirstName: first, LastName: last, Enabled: u.Enable == 1,
		Credentials: []directoryCredential{{Type: "password", Value: u.Password, Temporary: true}},
	})
	if err != nil {
		return u, err
	}
	u.Password = utils.BcryptHash(secret())
	u.UUID = uuid.New()
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&u).Error; err != nil {
			return err
		}
		key := strconv.FormatUint(uint64(u.ID), 10)
		account := model.IdentityAccount{Issuer: r.cfg.Issuer, Subject: remote.ID, AdminUserID: u.ID, AdminBindingKey: &key, LocalNickname: localNickname}
		if err := tx.Create(&account).Error; err != nil {
			return err
		}
		if options.ConsoleAdmission {
			return tx.Create(&model.ConsoleAdmission{IdentityAccountID: account.ID, Active: true, UpdatedAt: time.Now()}).Error
		}
		return nil
	})
	if err != nil {
		// Leave an unusable orphan rather than deleting a potentially linked identity.
		remote.Enabled = false
		_ = r.directory.Update(ctx, remote)
		return u, errors.New("本地建档失败，身份中心账号已尝试停用；请核对并显式绑定后重试")
	}
	return u, nil
}

func (r *identityRuntime) managedAdminAccount(db *gorm.DB, userID uint) (model.IdentityAccount, error) {
	var account model.IdentityAccount
	err := db.First(&account, "admin_user_id = ? AND issuer = ?", userID, r.cfg.Issuer).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = errors.New("后台用户尚未绑定统一身份")
	}
	return account, err
}

func (r *identityRuntime) UpdateManagedAdmin(ctx context.Context, actor uint, u model.SysUser) error {
	if u.Enable != 1 && u.Enable != 2 {
		return errors.New("账号状态无效")
	}
	updates := map[string]any{"nick_name": u.NickName, "email": u.Email, "phone": u.Phone, "header_img": u.HeaderImg, "enable": u.Enable}
	if u.Enable == 2 {
		return r.disableManagedAdmin(ctx, actor, u.ID, updates)
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := lockManagedAdmin(tx, u.ID)
		if err != nil {
			return err
		}
		account, err := r.managedAdminAccount(tx, u.ID)
		if err != nil {
			return err
		}
		remote, err := r.directory.User(ctx, account.Subject)
		if err != nil && (!errors.Is(err, ErrIdentityDenied) || remote.ID != account.Subject) {
			return err
		}
		if current.Enable != 1 {
			if err := revokeManagedAdminAccess(tx, actor, u.ID, account.ID); err != nil {
				return err
			}
		}
		if account.AdminDisablePending {
			if err := tx.Model(&account).Update("admin_disable_pending", false).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&current).Updates(updates).Error; err != nil {
			return err
		}
		setManagedAdminProfile(&remote, u.NickName, u.Email, account.LocalNickname)
		remote.Enabled = true
		return r.directory.Update(ctx, remote)
	})
}

// RemoveIdentityMiniLinks clears local mini-program bindings and existing sessions.
// This does not revoke the user's shared Keycloak session or other applications.
func RemoveIdentityMiniLinks(tx *gorm.DB, issuer, subject string) error {
	if issuer == "" || subject == "" {
		return nil
	}
	return removeLocalMiniLinks(tx, "issuer = ? AND subject = ?", issuer, subject)
}

func removeLocalMiniLinks(tx *gorm.DB, condition string, issuer, subject string) error {
	for _, table := range []string{"site_wechat_mini_bindings", "site_wechat_sessions"} {
		if tx.Migrator().HasTable(table) {
			if err := tx.Table(table).Where(condition, issuer, subject).Delete(map[string]any{}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *identityRuntime) DeleteManagedAdmin(ctx context.Context, actor, id uint) error {
	// Removal is local. A shared identity may still be needed by other systems.
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := lockManagedAdmin(tx.Unscoped(), id)
		if err != nil || current.DeletedAt.Valid {
			return err
		}
		var accounts []model.IdentityAccount
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("admin_user_id = ?", id).Find(&accounts).Error; err != nil {
			return err
		}
		if current.UUID != uuid.Nil {
			if err := removeLocalMiniLinks(tx, "issuer LIKE ? AND subject = ?", "%/api/site-wechat/local", current.UUID.String()); err != nil {
				return err
			}
		}
		for _, account := range accounts {
			if err := RemoveIdentityMiniLinks(tx, account.Issuer, account.Subject); err != nil {
				return err
			}
			if err := revokeManagedAdminAccess(tx, actor, id, account.ID); err != nil {
				return err
			}
			if err := tx.Model(&model.ConsoleAdmission{}).Where("identity_account_id = ?", account.ID).Update("active", false).Error; err != nil {
				return err
			}
			if err := tx.Model(&account).Updates(map[string]any{
				"admin_user_id": 0, "admin_binding_key": nil, "admin_disable_pending": false, "admin_detached": true,
			}).Error; err != nil {
				return err
			}
		}
		if len(accounts) == 0 && revokeManagedAdminGrants != nil {
			if err := revokeManagedAdminGrants(tx, actor, id); err != nil {
				return err
			}
		}
		if err := tx.Where("sys_user_id = ?", id).Delete(&model.SysUserAuthority{}).Error; err != nil {
			return err
		}
		return tx.Delete(&current).Error
	})
}

func (r *identityRuntime) disableManagedAdmin(ctx context.Context, actor, id uint, updates map[string]any) error {
	db := r.db.WithContext(ctx)
	err := db.Transaction(func(tx *gorm.DB) error {
		if _, err := lockManagedAdmin(tx, id); err != nil {
			return err
		}
		account, err := r.managedAdminAccount(tx, id)
		if err != nil {
			return err
		}
		if err := revokeManagedAdminAccess(tx, actor, id, account.ID); err != nil {
			return err
		}
		if err := tx.Model(&account).Update("admin_disable_pending", true).Error; err != nil {
			return err
		}
		return tx.Model(&model.SysUser{}).Where("id = ?", id).Updates(updates).Error
	})
	if err != nil {
		return err
	}
	// Local access is already closed. Serialize the provider update with a later enable.
	err = db.Transaction(func(tx *gorm.DB) error {
		current, err := lockManagedAdmin(tx.Unscoped(), id)
		if err != nil {
			return err
		}
		if current.DeletedAt.Valid || current.Enable == 1 {
			return nil
		}
		account, err := r.managedAdminAccount(tx, id)
		if err != nil {
			return err
		}
		if account.AdminDisablePending {
			if err := r.syncAdminDisable(ctx, account, current); err != nil {
				return err
			}
			if err := tx.Model(&account).Update("admin_disable_pending", false).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrManagedAdminDisablePending, err)
	}
	return nil
}

func (r *identityRuntime) syncAdminDisable(ctx context.Context, account model.IdentityAccount, user model.SysUser) error {
	remote, err := r.directory.User(ctx, account.Subject)
	if err != nil && !errors.Is(err, ErrIdentityDenied) {
		return err
	}
	if remote.ID != account.Subject {
		return nil // The provider account no longer exists.
	}
	setManagedAdminProfile(&remote, user.NickName, user.Email, account.LocalNickname)
	remote.Enabled = false
	if err := r.directory.Update(ctx, remote); err != nil {
		return err
	}
	return r.directory.EndSessions(ctx, account.Subject)
}

func setManagedAdminProfile(remote *directoryUser, name, email string, localNickname bool) {
	if !localNickname {
		remote.FirstName = name
	}
	if remote.Email != email {
		remote.EmailVerified = false
	}
	remote.Email = email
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

func (r *identityRuntime) syncIdentityProfile(ctx context.Context, account model.IdentityAccount, remote directoryUser) error {
	id := account.AdminUserID
	if id == 0 {
		return ErrIdentityDenied
	}
	enabled := 2
	if remote.Enabled {
		enabled = 1
	}
	updates := map[string]any{"email": remote.Email, "enable": enabled}
	if !account.LocalNickname {
		name := remote.FirstName
		if name == "" {
			name = remote.Username
		}
		updates["nick_name"] = name
	}
	db := r.db.WithContext(ctx)
	update := func(tx *gorm.DB) error {
		pending := tx.Model(&model.IdentityAccount{}).Select("1").Where("admin_user_id = ? AND issuer = ? AND admin_disable_pending = ?", id, r.cfg.Issuer, true)
		return tx.Model(&model.SysUser{}).Where("id = ? AND NOT EXISTS (?)", id, pending).Updates(updates).Error
	}
	if remote.Enabled || revokeManagedAdminGrants == nil {
		return update(db)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if _, err := lockManagedAdmin(tx, id); err != nil {
			return err
		}
		if err := revokeManagedAdminGrants(tx, 0, id); err != nil {
			return err
		}
		return update(tx)
	})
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
