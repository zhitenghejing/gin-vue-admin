package system

import (
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	sysService "github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
)

var userActions = map[string]struct{ path, method string }{
	"create":        {"/user/admin_register", http.MethodPost},
	"edit":          {"/user/setUserInfo", http.MethodPut},
	"delete":        {"/user/deleteUser", http.MethodDelete},
	"assignRoles":   {"/user/setUserAuthorities", http.MethodPost},
	"bindIdentity":  {"/user/bindIdentity", http.MethodPost},
	"resetPassword": {"/user/resetPassword", http.MethodPost},
}

func allowedUserAction(c *gin.Context, action string) bool {
	claims, err := utils.GetClaims(c)
	route, exists := userActions[action]
	if err != nil || claims == nil || !exists {
		return false
	}
	e := utils.GetCasbin()
	if e == nil {
		return false
	}
	allowed, err := e.Enforce(strconv.FormatUint(uint64(claims.AuthorityId), 10), route.path, route.method)
	return err == nil && allowed
}

func userTargetAllowed(c *gin.Context, user model.SysUser) bool {
	actorRole := utils.GetUserAuthorityId(c)
	scope, err := userService.DelegatedUserRoles(global.GVA_DB.WithContext(c.Request.Context()), actorRole)
	if err != nil {
		return false
	}
	return targetInScope(actorRole, scope, user)
}

func targetInScope(actorRole uint, scope map[uint]string, user model.SysUser) bool {
	if scope != nil {
		return sysService.UserRolesInScope(scope, user)
	}
	return userService.CheckManagedUserRoles(actorRole, user) == nil
}

func requireUserAction(c *gin.Context, action string, target uint) bool {
	allowed := allowedUserAction(c, action) && (action == "create" || target != 0)
	if allowed && target != 0 {
		user, err := userService.FindUserById(int(target))
		allowed = err == nil && userTargetAllowed(c, *user)
	}
	if action == "delete" && target == utils.GetUserID(c) {
		allowed = false
	}
	if !allowed {
		response.FailWithMessage("无权执行该用户操作", c)
	}
	return allowed
}

func userActionPermissions(c *gin.Context, users []model.SysUser, scope map[uint]string) map[uint]map[string]bool {
	base := map[string]bool{}
	for action := range userActions {
		base[action] = allowedUserAction(c, action)
	}
	permissions := make(map[uint]map[string]bool, len(users))
	for _, user := range users {
		actions := map[string]bool{}
		inScope := targetInScope(utils.GetUserAuthorityId(c), scope, user)
		for action := range userActions {
			actions[action] = inScope && base[action]
		}
		actions["delete"] = actions["delete"] && user.ID != utils.GetUserID(c)
		actions["bindIdentity"] = actions["bindIdentity"] && global.GVA_CONFIG.Identity.Enabled
		actions["resetPassword"] = actions["resetPassword"] && !global.GVA_CONFIG.Identity.Enabled
		permissions[user.ID] = actions
	}
	return permissions
}
