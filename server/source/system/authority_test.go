package system

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestFirstAdministratorProfileAndMenus(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "seed.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	previous := global.GVA_DB
	t.Cleanup(func() {
		global.GVA_DB = previous
		_ = sqlDB.Close()
	})
	global.GVA_DB = db
	ctx := context.WithValue(context.Background(), "db", db)
	seeds := []system.SubInitializer{&initAuthority{}, &initMenu{}, &initUser{}, &initMenuAuthority{}}
	for _, seed := range seeds {
		ctx, err = seed.MigrateTable(ctx)
		require.NoError(t, err)
	}
	require.NoError(t, db.AutoMigrate(&model.SysAuthorityBtn{}))
	for _, seed := range seeds {
		ctx, err = seed.InitializeData(ctx)
		require.NoError(t, err)
	}

	users := system.UserService{}
	first, err := users.FindUserById(1)
	require.NoError(t, err)
	profile, err := users.GetUserInfo(first.UUID)
	require.NoError(t, err)
	require.Equal(t, uint(888), profile.AuthorityId)
	require.Equal(t, "超级管理员", profile.Authority.AuthorityName)
	require.Equal(t, "dashboard", profile.Authority.DefaultRouter)
	menus, err := system.MenuServiceApp.GetMenuTree(profile.AuthorityId)
	require.NoError(t, err)
	var names []string
	for _, menu := range menus {
		names = append(names, menu.Name)
	}
	require.Subset(t, names, []string{"dashboard", "superAdmin"})

	demo, err := users.FindUserById(2)
	require.NoError(t, err)
	other, err := users.GetUserInfo(demo.UUID)
	require.NoError(t, err)
	require.Len(t, other.Authorities, 1)
	require.Equal(t, uint(9528), other.Authorities[0].AuthorityId)
	require.True(t, (&initUser{}).DataInserted(ctx))
}
