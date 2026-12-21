package response

import (
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
)

type SysUserResponse struct {
	User system.SysUser `json:"user"`
}

type ConsoleUser struct {
	system.SysUser
	IdentityBound    bool `json:"identityBound"`
	ConsoleAdmission bool `json:"consoleAdmission"`
}

type ConsoleUserPage struct {
	DelegatedRoles map[uint]string          `json:"delegatedRoles"`
	CanCreateUser  bool                     `json:"canCreateUser"`
	UserActions    map[uint]map[string]bool `json:"userActions"`
	response.PageResult
	CanManageWechatBindings   bool `json:"canManageWechatBindings,omitempty"`
	ConsoleAdmissionRequired  bool `json:"consoleAdmissionRequired"`
	CanManageConsoleAdmission bool `json:"canManageConsoleAdmission"`
}

type LoginResponse struct {
	User      system.SysUser `json:"user"`
	Token     string         `json:"token"`
	ExpiresAt int64          `json:"expiresAt"`
}
