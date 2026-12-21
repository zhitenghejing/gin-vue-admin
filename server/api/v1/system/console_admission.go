package system

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	systemReq "github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	systemRes "github.com/flipped-aurora/gin-vue-admin/server/model/system/response"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	sysService "github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
)

func checkConsoleRoles(c *gin.Context, selected uint, roles []uint) error {
	if !slices.Contains(roles, selected) || selected == 0 {
		return errors.New("请设置有效的中控用户角色")
	}
	actorRole := utils.GetUserAuthorityId(c)
	scope, err := userService.DelegatedUserRoles(global.GVA_DB.WithContext(c.Request.Context()), actorRole)
	if err != nil {
		return err
	}
	for _, role := range roles {
		if scope != nil {
			if _, ok := scope[role]; !ok {
				return errors.New("无权管理该用户的中控角色")
			}
			continue
		}
		var authority model.SysAuthority
		if err := global.GVA_DB.WithContext(c.Request.Context()).First(&authority, "authority_id = ?", role).Error; err != nil {
			return errors.New("请设置有效的中控用户角色")
		}
		if err := sysService.AuthorityServiceApp.CheckAuthorityIDAuth(actorRole, role); err != nil {
			return errors.New("无权管理该用户的中控角色")
		}
	}
	return nil
}

func canManageConsoleAdmission(c *gin.Context) bool {
	cfg := global.GVA_CONFIG.Identity
	if !cfg.Enabled || !cfg.RequireCompanyAdmission {
		return false
	}
	claims, err := utils.GetClaims(c)
	if err != nil || claims == nil {
		return false
	}
	enforcer := utils.GetCasbin()
	if enforcer == nil {
		return false
	}
	allowed, err := enforcer.Enforce(strconv.FormatUint(uint64(claims.AuthorityId), 10), "/user/setConsoleAdmission", http.MethodPost)
	return err == nil && allowed &&
		sitecontrol.RequireOperator(c, sitecontrol.Service{DB: global.GVA_DB, Issuer: cfg.Issuer}) == nil
}

func companyUserRows(ctx context.Context, list []model.SysUser) ([]systemRes.ConsoleUser, error) {
	rows := make([]systemRes.ConsoleUser, len(list))
	if len(list) == 0 {
		return rows, nil
	}
	ids := make([]uint, len(list))
	for i, user := range list {
		ids[i] = user.ID
		rows[i].SysUser = user
	}
	var bindings []struct {
		AdminUserID uint
		Active      bool
	}
	err := global.GVA_DB.WithContext(ctx).Model(&model.IdentityAccount{}).
		Select("identity_accounts.admin_user_id, COALESCE(admission.active, false) AS active").
		Joins("LEFT JOIN console_admissions AS admission ON admission.identity_account_id = identity_accounts.id").
		Where("identity_accounts.issuer = ? AND identity_accounts.customer_employee = ? AND identity_accounts.admin_user_id IN ?",
			global.GVA_CONFIG.Identity.Issuer, false, ids).
		Find(&bindings).Error
	if err != nil {
		return nil, err
	}
	status := make(map[uint]bool, len(bindings))
	for _, binding := range bindings {
		status[binding.AdminUserID] = binding.Active
	}
	for i := range rows {
		rows[i].ConsoleAdmission, rows[i].IdentityBound = status[rows[i].ID]
	}
	return rows, nil
}

// SetConsoleAdmission changes eligibility for the company console.
// @Tags Identity
// @Summary 开通或撤销公司账号的中控准入
// @Security ApiKeyAuth
// @Accept json
// @Param data body systemReq.SetConsoleAdmission true "用户 ID 与准入状态"
// @Success 200 {object} response.Response
// @Router /user/setConsoleAdmission [post]
func (*IdentityApi) SetConsoleAdmission(c *gin.Context) {
	if !canManageConsoleAdmission(c) {
		response.FailWithMessage("没有中控准入管理权限", c)
		return
	}
	var input systemReq.SetConsoleAdmission
	if err := c.ShouldBindJSON(&input); err != nil {
		response.FailWithMessage("中控准入参数无效", c)
		return
	}
	if input.ID == utils.GetUserID(c) {
		response.FailWithMessage("请由其他准入管理员处理当前账号", c)
		return
	}
	var user model.SysUser
	if err := global.GVA_DB.WithContext(c.Request.Context()).Preload("Authorities").First(&user, input.ID).Error; err != nil {
		response.FailWithMessage("找不到公司账号", c)
		return
	}
	roles := make([]uint, 0, len(user.Authorities))
	for _, role := range user.Authorities {
		roles = append(roles, role.AuthorityId)
	}
	if err := checkConsoleRoles(c, user.AuthorityId, roles); err != nil {
		response.FailWithMessage(err.Error(), c)
		return
	}
	r, err := identityService.Runtime()
	if err != nil {
		identityFailure(c, err)
		return
	}
	if err := r.SetCompanyConsoleAdmission(c.Request.Context(), input.ID, *input.Active); err != nil {
		response.FailWithMessage("中控准入更新失败，请确认账号已绑定统一身份", c)
		return
	}
	response.OkWithMessage("中控准入已更新", c)
}
