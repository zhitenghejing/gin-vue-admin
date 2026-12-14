package sitecontrol

import (
	"net/http/httptest"
	"strconv"
	"testing"

	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOperatorDefaultsToAdmittedSuperAdminSession(t *testing.T) {
	t.Setenv("GVA_SITE_CONTROL_ENABLED", "true")
	t.Setenv("GVA_SITE_CONTROL_ADMIN_USER_IDS", "")
	s := openService(t)
	s.Issuer = testIssuer
	first := dispatchAccount(t, s, "first", dispatchAccountOptions{})
	second := dispatchAccount(t, s, "second", dispatchAccountOptions{})
	check := func(actor Actor, role uint) error {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("GET", "/site-control/overview", nil)
		c.Set("claims", &request.CustomClaims{BaseClaims: request.BaseClaims{ID: actor.ID, AuthorityId: role}, SessionID: actor.SessionID})
		return RequireOperator(c, s)
	}
	require.NoError(t, check(first, 888))
	require.NoError(t, check(second, 888))
	require.ErrorIs(t, check(second, 9528), ErrDenied)
	for i, opts := range []dispatchAccountOptions{{disabled: true}, {notAdmitted: true}, {noRole: true}} {
		account := dispatchAccount(t, s, "denied-"+strconv.Itoa(i), opts)
		require.ErrorIs(t, check(account, 888), ErrDenied)
	}

	t.Setenv("GVA_SITE_CONTROL_ADMIN_USER_IDS", strconv.Itoa(int(first.ID)))
	require.NoError(t, check(first, 888))
	require.ErrorIs(t, check(first, 9528), ErrDenied)
	require.ErrorIs(t, check(second, 888), ErrDenied)
	t.Setenv("GVA_SITE_CONTROL_ADMIN_USER_IDS", "broken")
	require.ErrorIs(t, check(first, 888), ErrDenied)
	t.Setenv("GVA_SITE_CONTROL_ADMIN_USER_IDS", "")

	// Switching to a lower role must never retain operator rights, even for user 1.
	require.NoError(t, s.DB.Create(&identity.SysAuthority{AuthorityId: 9528, AuthorityName: "测试角色"}).Error)
	require.NoError(t, s.DB.Create(&identity.SysUserAuthority{SysUserId: first.ID, SysAuthorityAuthorityId: 9528}).Error)
	require.NoError(t, s.DB.Model(&identity.AuthSession{}).Where("id = ?", first.SessionID).Update("authority_id", 9528).Error)
	require.ErrorIs(t, check(first, 888), ErrDenied)
	require.ErrorIs(t, check(first, 9528), ErrDenied)
}

func TestSiteMenusRespectExplicitOperatorsSharingARole(t *testing.T) {
	menu := func(name string) identity.SysMenu {
		return identity.SysMenu{SysBaseMenu: identity.SysBaseMenu{Name: name}}
	}
	visible := func(id, role uint) []identity.SysMenu {
		root := menu("site-control")
		root.Children = []identity.SysMenu{menu("site-control-my-sites"), menu("site-control-manage"),
			menu("site-control-audit"), menu("site-control-wechat")}
		return FilterSessionMenus([]identity.SysMenu{menu("dashboard"), root, menu(alertMenuName)}, id, role)
	}
	t.Setenv("GVA_SITE_CONTROL_ADMIN_USER_IDS", "")
	all := visible(1, 888)
	require.Len(t, all, 3)
	require.Len(t, all[1].Children, 4)
	require.Equal(t, all, visible(2, 888))
	basic := visible(2, 9528)
	require.Len(t, basic, 2)
	require.Equal(t, "dashboard", basic[0].Name)
	require.Equal(t, []identity.SysMenu{menu("site-control-my-sites")}, basic[1].Children)
	t.Setenv("GVA_SITE_CONTROL_ADMIN_USER_IDS", "1")
	require.Equal(t, all, visible(1, 888))
	require.Equal(t, basic, visible(2, 888))
}
