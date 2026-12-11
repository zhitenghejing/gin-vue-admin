package system

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const companySuperAdminRoleID = 888

// BootstrapCompanyConsole installs the platform seed in a dedicated empty
// PostgreSQL schema, then explicitly binds and admits the selected account.
// It must be run before serving a new deployment.
func (r *identityRuntime) BootstrapCompanyConsole(ctx context.Context, adminID uint, subject string) error {
	if r.db.Dialector.Name() != "postgres" || !r.cfg.RequireCompanyAdmission || adminID == 0 || subject == "" || len(subject) > 191 {
		return errors.New("公司中控初始化要求 PostgreSQL、启用中控准入及显式管理员身份")
	}
	remote, err := r.directory.User(ctx, subject)
	if err != nil {
		return fmt.Errorf("无法验证显式指定的 Keycloak 管理员: %w", err)
	}
	if strings.TrimSpace(remote.Username) == "" {
		return errors.New("Keycloak 管理员资料缺少账号名")
	}
	if _, customer := remote.Attributes[customerBusinessIDAttribute]; customer {
		return ErrIdentityDenied
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(74609283312608417)").Error; err != nil {
			return err
		}
		var hasUsers bool
		if err := tx.Raw("SELECT to_regclass('sys_users') IS NOT NULL").Scan(&hasUsers).Error; err != nil {
			return err
		}
		if !hasUsers {
			if adminID != 1 {
				return errors.New("全新数据库的初始管理员本地 ID 必须为 1")
			}
			if err := seedCompanyDB(ctx, tx, remote); err != nil {
				return err
			}
		}
		var user model.SysUser
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("Authorities").First(&user, adminID).Error; err != nil {
			return fmt.Errorf("找不到显式指定的本地管理员: %w", err)
		}
		if user.Enable != 1 || user.AuthorityId == 0 {
			return errors.New("显式指定的本地管理员处于关闭状态或没有角色")
		}
		hasRole := false
		for _, role := range user.Authorities {
			if role.AuthorityId == user.AuthorityId {
				hasRole = true
				break
			}
		}
		if !hasRole {
			return errors.New("显式指定的本地管理员未分配当前角色")
		}
		bootstrap := *r
		bootstrap.db = tx
		if err := bootstrap.Migrate(ctx); err != nil {
			return err
		}
		if err := bootstrap.BindAdmin(ctx, adminID, subject); err != nil {
			return err
		}
		account, err := bootstrap.managedAdminAccount(tx, adminID)
		if err != nil {
			return err
		}
		var admission model.ConsoleAdmission
		switch err := tx.First(&admission, "identity_account_id = ?", account.ID).Error; {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if user.AuthorityId != companySuperAdminRoleID {
				return errors.New("初次启用公司中控准入需要选择致慧超级管理员")
			}
			return bootstrap.SetCompanyConsoleAdmission(ctx, adminID, true)
		case err != nil:
			return err
		case !admission.Active:
			return errors.New("该管理员的准入已明确撤销，安装过程不会重新授予")
		default:
			return nil
		}
	})
}

func seedCompanyDB(ctx context.Context, tx *gorm.DB, admin directoryUser) error {
	var tables int64
	if err := tx.Raw("SELECT count(*) FROM pg_catalog.pg_tables WHERE schemaname = current_schema()").Scan(&tables).Error; err != nil {
		return err
	}
	if tables != 0 {
		return errors.New("目标 PostgreSQL schema 已包含表，拒绝初始化以保护现有数据")
	}
	if len(initializers) == 0 {
		return errors.New("未加载致慧初始化模块")
	}
	ordered := append(initSlice(nil), initializers...)
	sort.Sort(ordered)
	ctx = context.WithValue(ctx, "db", tx)
	ctx = context.WithValue(ctx, "dbtype", Pgsql)
	// Unified login never needs this randomized local password.
	ctx = context.WithValue(ctx, "adminPassword", secret())
	handler := NewPgsqlInitHandler()
	if err := handler.InitTables(ctx, ordered); err != nil {
		return err
	}
	if err := handler.InitData(ctx, ordered); err != nil {
		return err
	}
	// The base initializer seeds a demo user and example contact information.
	// This fresh installation keeps only the nominated administrator.
	var demo model.SysUser
	if err := tx.First(&demo, "username = ?", "a303176530").Error; err != nil {
		return err
	}
	if err := tx.Model(&demo).Association("Authorities").Clear(); err != nil {
		return err
	}
	if err := tx.Unscoped().Delete(&demo).Error; err != nil {
		return err
	}
	name := strings.TrimSpace(admin.LastName + " " + admin.FirstName)
	if name == "" {
		name = admin.Username
	}
	return tx.Model(&model.SysUser{}).Where("id = ?", 1).Updates(map[string]any{
		"username": admin.Username, "nick_name": name, "email": admin.Email, "phone": "", "header_img": "",
	}).Error
}
