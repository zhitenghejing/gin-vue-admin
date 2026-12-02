package system

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestCompanyMenusPreserveRoleMenuScope(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "menus.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	previousDB, previousIdentity, previousMenus := global.GVA_DB, global.GVA_CONFIG.Identity, companyMenuIDs.Load()
	t.Cleanup(func() {
		global.GVA_DB, global.GVA_CONFIG.Identity = previousDB, previousIdentity
		companyMenuIDs.Store(previousMenus)
	})
	global.GVA_DB = db
	global.GVA_CONFIG.Identity.Enabled = true
	global.GVA_CONFIG.Identity.RequireCompanyAdmission = true
	companyMenuIDs.Store(nil)
	require.Empty(t, CompanyMenuIDs())
	require.NoError(t, db.AutoMigrate(&model.SysBaseMenu{}, &model.SysBaseMenuParameter{}, &model.SysAuthorityMenu{}, &model.SysAuthorityBtn{}))
	root := model.SysBaseMenu{Name: "site-control", Sort: 20}
	require.NoError(t, db.Create(&root).Error)
	customer := model.SysBaseMenu{Name: "site-control-my-sites", ParentId: root.ID, Sort: 1}
	management := model.SysBaseMenu{Name: "site-control-manage", ParentId: root.ID, Sort: 2}
	require.NoError(t, db.Create(&customer).Error)
	require.NoError(t, db.Create(&management).Error)
	for _, id := range []uint{root.ID, customer.ID, management.ID} {
		require.NoError(t, db.Create(&model.SysAuthorityMenu{MenuId: strconv.FormatUint(uint64(id), 10), AuthorityId: "9"}).Error)
	}
	RegisterCompanyMenus(root.ID, customer.ID)

	menus, err := MenuServiceApp.GetMenuTree(12, CompanyMenuIDs()...)
	require.NoError(t, err)
	require.Len(t, menus, 1)
	require.Equal(t, root.ID, menus[0].ID)
	require.Len(t, menus[0].Children, 1)
	require.Equal(t, customer.ID, menus[0].Children[0].ID)

	menus, err = MenuServiceApp.GetMenuTree(9, CompanyMenuIDs()...)
	require.NoError(t, err)
	require.Len(t, menus, 1)
	require.Len(t, menus[0].Children, 2)
	require.Equal(t, customer.ID, menus[0].Children[0].ID)
	require.Equal(t, management.ID, menus[0].Children[1].ID)

	global.GVA_CONFIG.Identity.RequireCompanyAdmission = false
	menus, err = MenuServiceApp.GetMenuTree(12, CompanyMenuIDs()...)
	require.NoError(t, err)
	require.Empty(t, menus)
}
