package sitewechat

import (
	"context"
	"errors"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type localAccountView struct {
	Username      string `json:"username"`
	PersonID      string `json:"personId"`
	TenantID      string `json:"tenantId"`
	LocalUsername string `json:"localUsername"`
	Active        bool   `json:"active"`
	Roster        string `json:"roster"`
}

type localAccountInput struct {
	ConfirmDeactivation bool   `json:"confirmDeactivation"`
	ExpectedSiteVersion uint64 `json:"expectedSiteVersion"`
	PersonID            string `json:"personId"`
	TenantID            string `json:"tenantId"`
	LocalUsername       string `json:"localUsername"`
	Active              bool   `json:"active"`
}

func (e endpoint) localAccountPerson(ctx context.Context) (sitecontrol.Person, error) {
	var person sitecontrol.Person
	err := e.control.DB.WithContext(ctx).First(&person, "issuer = ? AND subject = ?", e.localIssuer(), e.config.LocalUserID.String()).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return person, err
}

// getLocalAccount godoc
// @Tags SiteWechat
// @Summary 查看可登录小程序的 GVA 用户及站点人员关联
// @Security ApiKeyAuth
// @Success 200 {object} response.Response{data=localAccountView}
// @Router /site-control/wechat/local-account [get]
func (e endpoint) getLocalAccount(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if err := sitecontrol.RequireOperator(c, e.control); err != nil {
		response.FailWithMessage("仅授权管理员可以查看本地小程序账号", c)
		return
	}
	if e.config.LocalUserID == uuid.Nil {
		response.OkWithData(nil, c)
		return
	}
	ctx := c.Request.Context()
	user, err := system.UserServiceApp.EnabledLocalUser(e.control.DB.WithContext(ctx), e.config.LocalUserID)
	if errors.Is(err, system.ErrIdentityDenied) {
		response.OkWithData(nil, c)
		return
	}
	if err != nil {
		response.FailWithMessage("GVA 用户暂不可用", c)
		return
	}
	person, err := e.localAccountPerson(ctx)
	if err != nil {
		response.FailWithMessage("本地小程序账号暂不可用", c)
		return
	}
	view := localAccountView{Username: user.Username, PersonID: person.ID, TenantID: person.TenantID,
		LocalUsername: person.LocalUsername, Active: person.Active}
	if person.ID != "" {
		view.Roster, err = e.control.EmployeeRosterStatus(ctx, person)
		if err != nil {
			response.FailWithMessage("站点名册状态暂不可用", c)
			return
		}
	}
	response.OkWithData(view, c)
}

func (e endpoint) registerLocalPerson(ctx context.Context, actor uint, input localAccountInput) error {
	if strings.TrimSpace(input.LocalUsername) == "" || input.PersonID == "" && !input.Active {
		return sitecontrol.ErrInvalid
	}
	user, err := system.UserServiceApp.EnabledLocalUser(e.control.DB.WithContext(ctx), e.config.LocalUserID)
	if err != nil {
		return err
	}
	person, err := e.localAccountPerson(ctx)
	if err != nil {
		return err
	}
	if person.ID != input.PersonID {
		return sitecontrol.ErrConflict
	}
	_, err = e.control.SavePersonChange(ctx, actor, sitecontrol.PersonChange{ConfirmDeactivation: input.ConfirmDeactivation, ExpectedSiteVersion: input.ExpectedSiteVersion, Person: sitecontrol.Person{ID: person.ID, Kind: sitecontrol.Employee,
		Name: user.Username, TenantID: input.TenantID, Issuer: e.localIssuer(), Subject: user.UUID.String(),
		LocalUsername: input.LocalUsername, Active: input.Active}})
	return err
}

// saveLocalAccount godoc
// @Tags SiteWechat
// @Summary 将已有 GVA 用户关联至客户与夜莺人员
// @Security ApiKeyAuth
// @Param data body localAccountInput true "所属客户及已核验的夜莺用户名"
// @Success 200 {object} response.Response
// @Router /site-control/wechat/local-account [post]
func (e endpoint) saveLocalAccount(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if err := sitecontrol.RequireOperator(c, e.control); err != nil {
		response.FailWithMessage("仅授权管理员可以登记本地小程序账号", c)
		return
	}
	var input localAccountInput
	if err := miniBody(c, &input); err != nil {
		response.FailWithMessage("本地小程序账号登记表单无效", c)
		return
	}
	switch err := e.registerLocalPerson(c.Request.Context(), utils.GetUserID(c), input); {
	case err == nil:
		response.Ok(c)
	case errors.Is(err, system.ErrIdentityDenied):
		response.FailWithMessage("GVA 用户尚未启用本地登录", c)
	case errors.Is(err, sitecontrol.ErrInvalid) || errors.Is(err, gorm.ErrRecordNotFound):
		response.FailWithMessage("请选择所属客户并填写已核验的夜莺用户名", c)
	case errors.Is(err, sitecontrol.ErrConflict):
		response.FailWithMessage("账号关联冲突，请检查夜莺用户名和当前名册状态", c)
	default:
		response.FailWithMessage("本地小程序账号登记失败", c)
	}
}
