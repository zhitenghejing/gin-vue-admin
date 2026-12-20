package system

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	req "github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func TestUserActionPermissionsAndServerRefusal(t *testing.T) {
	oldDB, oldConfig, oldLog := global.GVA_DB, global.GVA_CONFIG, global.GVA_LOG
	t.Cleanup(func() { global.GVA_DB, global.GVA_CONFIG, global.GVA_LOG = oldDB, oldConfig, oldLog })
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/users.db"), &gorm.Config{})
	require.NoError(t, err)
	global.GVA_DB, global.GVA_LOG = db, zap.NewNop()
	global.GVA_CONFIG.Identity.Enabled = false
	global.GVA_CONFIG.System.UseStrictAuth = true
	require.NoError(t, db.AutoMigrate(&model.SysUser{}, &model.SysAuthority{}, &model.SysUserAuthority{}))
	root, manager, other := uint(0), uint(10), uint(90)
	for _, role := range []model.SysAuthority{{AuthorityId: 10, ParentId: &root}, {AuthorityId: 20, ParentId: &manager}, {AuthorityId: 90, ParentId: &root}, {AuthorityId: 91, ParentId: &other}} {
		require.NoError(t, db.Create(&role).Error)
	}
	target := model.SysUser{Username: "engineer", AuthorityId: 20, Authorities: []model.SysAuthority{{AuthorityId: 20}}, Enable: 1}
	require.NoError(t, db.Create(&target).Error)
	e := utils.GetCasbin()
	require.NotNil(t, e)
	previous, err := e.GetPolicy()
	require.NoError(t, err)
	t.Cleanup(func() {
		e.ClearPolicy()
		require.NoError(t, e.InvalidateCache())
		if len(previous) > 0 {
			_, _ = e.AddPolicies(previous)
		}
	})
	e.ClearPolicy()
	require.NoError(t, e.InvalidateCache())
	for _, action := range []string{"create", "assignRoles"} {
		route := userActions[action]
		_, err = e.AddPolicy("10", route.path, route.method)
		require.NoError(t, err)
	}
	ctx := func(body string) (*gin.Context, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("claims", &req.CustomClaims{BaseClaims: req.BaseClaims{ID: 999, AuthorityId: 10}})
		return c, w
	}
	c, _ := ctx("")
	actions := userActionPermissions(c, []model.SysUser{target}, nil)[target.ID]
	require.True(t, actions["assignRoles"])
	require.False(t, actions["edit"])
	require.False(t, actions["delete"])
	require.False(t, actions["bindIdentity"])
	require.True(t, allowedUserAction(c, "create"))
	for _, tc := range []struct {
		name, body string
		handler    gin.HandlerFunc
	}{
		{"edit", `{"ID":1,"nickName":"changed","authorityIds":[20]}`, new(BaseApi).SetUserInfo},
		{"delete", `{"id":1}`, new(BaseApi).DeleteUser},
		{"binding", `{"userId":1,"subject":"external"}`, new(IdentityApi).BindIdentity},
		{"reset", `{"ID":1,"password":"newpassword"}`, new(BaseApi).ResetPassword},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w := ctx(tc.body)
			tc.handler(c)
			var result struct{ Code int }
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.NotZero(t, result.Code, w.Body.String())
		})
	}

	// Company delegation is bounded even under the default non-strict configuration.
	global.GVA_CONFIG.Identity.Enabled = true
	global.GVA_CONFIG.Identity.RequireCompanyAdmission = true
	global.GVA_CONFIG.System.UseStrictAuth = false
	scope, err := userService.DelegatedUserRoles(db, 10)
	require.NoError(t, err)
	require.Equal(t, map[uint]string{20: ""}, scope)
	require.NoError(t, db.AutoMigrate(&model.IdentityAccount{}, &model.ConsoleAdmission{}))
	listCtx, listWriter := ctx(`{"page":1,"pageSize":10}`)
	new(BaseApi).GetUserList(listCtx)
	var page struct {
		Code int
		Data struct {
			DelegatedRoles map[uint]string
			UserActions    map[uint]map[string]bool
			CanCreateUser  bool
		}
	}
	require.NoError(t, json.Unmarshal(listWriter.Body.Bytes(), &page))
	require.Zero(t, page.Code)
	require.Equal(t, scope, page.Data.DelegatedRoles)
	require.True(t, page.Data.CanCreateUser)
	require.True(t, page.Data.UserActions[target.ID]["assignRoles"])
	require.False(t, page.Data.UserActions[target.ID]["delete"])
	require.False(t, page.Data.UserActions[target.ID]["bindIdentity"])
	require.False(t, page.Data.UserActions[target.ID]["edit"])
	require.NoError(t, checkConsoleRoles(c, 20, []uint{20}))
	for _, id := range []uint{10, 90, 91, model.SuperAdminAuthorityID} {
		require.Error(t, checkConsoleRoles(c, 20, []uint{20, id}))
		require.Error(t, userService.SetUserAuthorities(10, target.ID, []uint{id}))
	}
	require.NoError(t, userService.SetUserAuthorities(10, target.ID, []uint{20}))
	require.False(t, userTargetAllowed(c, model.SysUser{AuthorityId: 20, Authorities: []model.SysAuthority{{AuthorityId: 91}}}))
	global.GVA_CONFIG.Identity.Enabled = false
	global.GVA_CONFIG.System.UseStrictAuth = true
	// Authorized engineer registration and scoped role assignment remain available.
	c, w := ctx(`{"username":"newengineer","password":"secret123","nickName":"new","authorityId":20,"authorityIds":[20],"enable":1}`)
	new(BaseApi).Register(c)
	require.Contains(t, w.Body.String(), `"code":0`)
	c, w = ctx(`{"ID":1,"authorityIds":[20]}`)
	new(BaseApi).SetUserAuthorities(c)
	require.Contains(t, w.Body.String(), `"code":0`)
	// Editing cannot carry role assignment when only the edit action is granted.
	e.ClearPolicy()
	require.NoError(t, e.InvalidateCache())
	_, err = e.AddPolicy("10", "/user/setUserInfo", "PUT")
	require.NoError(t, err)
	c, w = ctx(`{"ID":1,"nickName":"changed","authorityIds":[20]}`)
	new(BaseApi).SetUserInfo(c)
	require.Contains(t, w.Body.String(), "无权")
	var unchanged model.SysUser
	require.NoError(t, db.First(&unchanged, target.ID).Error)
	require.Equal(t, target.NickName, unchanged.NickName)
	c, w = ctx(`{"ID":1,"nickName":"allowed edit","enable":1}`)
	new(BaseApi).SetUserInfo(c)
	require.Contains(t, w.Body.String(), `"code":0`)
	require.NoError(t, db.Preload("Authorities").First(&unchanged, target.ID).Error)
	require.Equal(t, "allowed edit", unchanged.NickName)
	require.Equal(t, uint(20), unchanged.AuthorityId)
	require.Len(t, unchanged.Authorities, 1)
	// Every existing target role must be in scope, not just the active role.
	target.Authorities = append(target.Authorities, model.SysAuthority{AuthorityId: 91})
	require.False(t, userTargetAllowed(c, target))
	require.NoError(t, db.Create(&model.SysUserAuthority{SysUserId: target.ID, SysAuthorityAuthorityId: 91}).Error)
	c, w = ctx(`{"ID":1,"nickName":"out of scope","enable":1}`)
	new(BaseApi).SetUserInfo(c)
	require.Contains(t, w.Body.String(), "无权")
	// An empty role selection is rejected instead of panicking or removing roles.
	require.Error(t, userService.SetUserAuthorities(10, target.ID, nil))
	// Revoked action grants must disappear from freshly loaded capabilities.
	e.ClearPolicy()
	require.NoError(t, e.InvalidateCache())
	require.False(t, allowedUserAction(c, "create"))
	require.False(t, userActionPermissions(c, []model.SysUser{target}, nil)[target.ID]["assignRoles"])
	// Requested registration roles are constrained even without console admission.
	c, w = ctx(`{"username":"newengineer","password":"secret123","nickName":"new","authorityId":91,"authorityIds":[91],"enable":1}`)
	e.ClearPolicy()
	require.NoError(t, e.InvalidateCache())
	_, err = e.AddPolicy("10", "/user/admin_register", "POST")
	require.NoError(t, err)
	new(BaseApi).Register(c)
	require.Contains(t, w.Body.String(), "无权管理")
}
