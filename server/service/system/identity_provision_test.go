package system

import (
	"context"
	"sync"
	"testing"

	gormadapter "github.com/casbin/gorm-adapter/v3"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/stretchr/testify/require"
)

func provisionTestRuntime(t *testing.T) (*identityRuntime, *identityTestDirectory) {
	t.Helper()
	r, d := newIdentityTestRuntime(t)
	r.cfg.AutoProvision = true
	r.cfg.DefaultAuthorityID = 999001
	require.NoError(t, r.db.AutoMigrate(&model.SysBaseMenu{}, &gormadapter.CasbinRule{}))
	require.NoError(t, r.InitLoginRole(context.Background()))
	return r, d
}

func TestIdentityJITCreatesMappingAndReusesUser(t *testing.T) {
	r, _ := provisionTestRuntime(t)
	ctx := context.Background()
	remote := directoryUser{ID: "new-subject", Username: "test_user01", FirstName: "Test User", Email: "test@example.invalid", Enabled: true}
	account, err := r.ensureAdminAccount(ctx, remote)
	require.NoError(t, err)
	require.NotZero(t, account.AdminUserID)
	var user model.SysUser
	require.NoError(t, r.db.Preload("Authorities").First(&user, account.AdminUserID).Error)
	require.Equal(t, "test_user01", user.Username)
	require.Equal(t, remote.Email, user.Email)
	require.Equal(t, r.cfg.DefaultAuthorityID, user.AuthorityId)
	require.Len(t, user.Authorities, 1)
	require.False(t, utils.BcryptCheck("", user.Password))
	require.NotEmpty(t, user.UUID.String())
	// Existing mappings retain administrator-assigned permissions, even if the signup role changes.
	require.NoError(t, r.db.Model(&model.SysUser{}).Where("id = ?", user.ID).Update("authority_id", 17).Error)
	r.cfg.DefaultAuthorityID = 17
	again, err := r.ensureAdminAccount(ctx, remote)
	require.NoError(t, err)
	require.Equal(t, account.ID, again.ID)
	require.Equal(t, user.ID, again.AdminUserID)
	var count int64
	require.NoError(t, r.db.Model(&model.SysUser{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func TestIdentityJITDoesNotMergeMatchingUsername(t *testing.T) {
	r, _ := provisionTestRuntime(t)
	ctx := context.Background()
	existing := model.SysUser{Username: "shared-name", Enable: 1, AuthorityId: 888}
	require.NoError(t, r.db.Create(&existing).Error)
	account, err := r.ensureAdminAccount(ctx, directoryUser{ID: "external-subject", Username: "shared-name", Enabled: true})
	require.NoError(t, err)
	require.NotEqual(t, existing.ID, account.AdminUserID)
	var user model.SysUser
	require.NoError(t, r.db.First(&user, account.AdminUserID).Error)
	require.NotEqual(t, existing.Username, user.Username)
	require.Equal(t, r.cfg.DefaultAuthorityID, user.AuthorityId)
	// Deleted local users are not silently recreated from their retained identity mapping.
	require.NoError(t, r.db.Delete(&user).Error)
	same, err := r.ensureAdminAccount(ctx, directoryUser{ID: "external-subject", Username: "shared-name", Enabled: true})
	require.NoError(t, err)
	require.Equal(t, user.ID, same.AdminUserID)
	_, err = r.localUser(ctx, model.AuthSession{Kind: identityAdmin, UserID: user.ID, AuthorityID: r.cfg.DefaultAuthorityID})
	require.Error(t, err)
}

func TestIdentityJITConcurrencyCreatesOneUser(t *testing.T) {
	r, _ := provisionTestRuntime(t)
	ctx := context.Background()
	db, err := r.db.DB()
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	remote := directoryUser{ID: "concurrent", Username: "concurrent-user", Enabled: true}
	var group sync.WaitGroup
	errors := make(chan error, 6)
	ids := make(chan uint, 6)
	for i := 0; i < 6; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			account, err := r.ensureAdminAccount(ctx, remote)
			errors <- err
			ids <- account.AdminUserID
		}()
	}
	group.Wait()
	close(errors)
	close(ids)
	for err := range errors {
		require.NoError(t, err)
	}
	var first uint
	for id := range ids {
		if first == 0 {
			first = id
		}
		require.Equal(t, first, id)
	}
	for _, entity := range []any{&model.SysUser{}, &model.IdentityAccount{}, &model.SysUserAuthority{}} {
		var count int64
		require.NoError(t, r.db.Model(entity).Count(&count).Error)
		require.EqualValues(t, 1, count)
	}
}

func TestIdentityJITMissingRoleRollsBack(t *testing.T) {
	r, _ := provisionTestRuntime(t)
	ctx := context.Background()
	r.cfg.DefaultAuthorityID = 1234567
	_, err := r.ensureAdminAccount(ctx, directoryUser{ID: "bad-role", Username: "missing-role", Enabled: true})
	require.ErrorIs(t, err, ErrIdentityDefaultRole)
	for _, entity := range []any{&model.SysUser{}, &model.IdentityAccount{}} {
		var count int64
		require.NoError(t, r.db.Model(entity).Count(&count).Error)
		require.Zero(t, count)
	}
	r.cfg.AutoProvision = false
	_, err = r.ensureAdminAccount(ctx, directoryUser{ID: "disabled-provisioning", Enabled: true})
	require.ErrorIs(t, err, ErrIdentityNotEnrolled)
	_, err = r.ensureAdminAccount(ctx, directoryUser{ID: "disabled-user", Enabled: false})
	require.ErrorIs(t, err, ErrIdentityDenied)
}

func TestIdentityDefaultRoleIsMinimalAndIdempotent(t *testing.T) {
	r, _ := provisionTestRuntime(t)
	require.NoError(t, r.InitLoginRole(context.Background()))
	var rules []gormadapter.CasbinRule
	require.NoError(t, r.db.Where("v0 = ?", "999001").Find(&rules).Error)
	require.Len(t, rules, 3)
	permissions := map[string]string{}
	for _, rule := range rules {
		permissions[rule.V1] = rule.V2
	}
	require.Equal(t, map[string]string{"/menu/getMenu": "POST", "/user/getUserInfo": "GET", "/user/setUserAuthority": "POST"}, permissions)
	var role model.SysAuthority
	require.NoError(t, r.db.First(&role, "authority_id = ?", r.cfg.DefaultAuthorityID).Error)
	require.Equal(t, identityWelcomeRoute, role.DefaultRouter)
	var links []model.SysAuthorityMenu
	require.NoError(t, r.db.Find(&links).Error)
	require.Len(t, links, 1)
}
