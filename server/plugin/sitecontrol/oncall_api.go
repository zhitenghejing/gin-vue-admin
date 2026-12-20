package sitecontrol

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// @Tags SiteControl
// @Summary 查看客户电话值班表及网关配置状态
// @Description 仅限已登录的中控管理员，需具备对应接口的访问权限。
// @Security ApiKeyAuth
// @Success 200 {object} response.Response{data=onCallSettings}
// @Router /site-control/alerts/oncall [get]
func (a API) getOnCall(c *gin.Context) {
	if _, err := a.actor(c, true); err != nil {
		writeResult(c, nil, err)
		return
	}
	out, err := a.service.onCallSettings(c.Request.Context())
	writeResult(c, out, err)
}

// @Tags SiteControl
// @Summary 更新客户电话值班表并停止旧排班待拨任务
// @Description 仅限已登录的中控管理员，需具备对应接口的访问权限。
// @Security ApiKeyAuth
// @Param body body onCallPolicy true "按北京时间每周循环的值班表"
// @Success 200 {object} response.Response
// @Router /site-control/alerts/oncall [post]
func (a API) saveOnCall(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var p onCallPolicy
	if err := readJSON(c, &p); err != nil {
		writeResult(c, nil, err)
		return
	}
	writeResult(c, nil, a.service.saveOnCall(c.Request.Context(), actor.ID, p))
}

// @Tags SiteControlMachine
// @Summary 外呼网关上报通话事件，按键 1 确认
// @Accept json
// @Param Authorization header string true "Bearer <外呼回调密钥>"
// @Param body body callEvent true "事件 answered、busy、no_answer、failed、hangup 或 dtmf（digit 为字符串 1）"
// @Success 204
// @Failure 400
// @Failure 401
// @Failure 503
// @Router /site-control/alerts/oncall/callback [post]
func (a API) onCallCallback(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	gateway := a.service.onCall
	if gateway == nil || subtle.ConstantTimeCompare([]byte(c.GetHeader("Authorization")), []byte("Bearer "+gateway.CallbackToken)) != 1 {
		c.Status(http.StatusUnauthorized)
		return
	}
	var event callEvent
	if readVPNRequest(c, &event) != nil {
		c.Status(http.StatusBadRequest)
		return
	}
	err := a.service.callResult(c.Request.Context(), event, time.Now().UTC())
	switch {
	case errors.Is(err, ErrInvalid):
		c.Status(http.StatusBadRequest)
	case err != nil:
		c.Status(http.StatusServiceUnavailable)
	default:
		c.Status(http.StatusNoContent)
	}
}
