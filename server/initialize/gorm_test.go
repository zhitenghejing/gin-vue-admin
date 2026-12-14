package initialize

import (
	"path/filepath"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func TestRegisterTablesUpgradesOnlyLegacySuperAdminName(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "upgrade.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	prevDB, prevLog, disabled := global.GVA_DB, global.GVA_LOG, global.GVA_CONFIG.System.DisableAutoMigrate
	t.Cleanup(func() {
		global.GVA_DB, global.GVA_LOG, global.GVA_CONFIG.System.DisableAutoMigrate = prevDB, prevLog, disabled
		_ = sqlDB.Close()
	})
	global.GVA_DB, global.GVA_LOG, global.GVA_CONFIG.System.DisableAutoMigrate = db, zap.NewNop(), false
	require.NoError(t, db.AutoMigrate(&model.SysAuthority{}))
	root := uint(0)
	require.NoError(t, db.Create(&[]model.SysAuthority{
		{AuthorityId: 888, AuthorityName: "普通用户", ParentId: &root},
		{AuthorityId: 8881, AuthorityName: "普通用户", ParentId: &root},
	}).Error)
	name := func(id uint) string {
		a, err := system.AuthorityServiceApp.GetAuthorityInfo(model.SysAuthority{AuthorityId: id})
		require.NoError(t, err)
		return a.AuthorityName
	}
	RegisterTables()
	require.Equal(t, "超级管理员", name(888))
	require.Equal(t, "普通用户", name(8881))
	_, err = system.AuthorityServiceApp.UpdateAuthority(model.SysAuthority{AuthorityId: 888, AuthorityName: "运维负责人"})
	require.NoError(t, err)
	RegisterTables()
	require.Equal(t, "运维负责人", name(888))
}
