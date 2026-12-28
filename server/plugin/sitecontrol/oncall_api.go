package sitecontrol

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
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
// @Summary 添加或更新客户报警策略并停止旧策略待拨任务
// @Description 仅限已登录的中控管理员，需具备对应接口的访问权限。
// @Security ApiKeyAuth
// @Param body body onCallPolicy true "客户独立电话接口和非工作时间策略，按北京时间首次接收时刻匹配恢复等待时间，最多 3 个自定义时段加默认时段"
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
	if p.AfterHours == nil && p.Version == 0 {
		writeResult(c, nil, ErrInvalid)
		return
	}
	writeResult(c, nil, a.service.saveOnCall(c.Request.Context(), actor.ID, p))
}

// @Tags SiteControl
// @Summary 即时启停客户报警策略或批量保存客户调班调休清单
// @Security ApiKeyAuth
// @Param body body onCallAdjustment true "客户、版本及 enabled 或 exceptions，二选一"
// @Success 200 {object} response.Response{data=policyRef}
// @Router /site-control/alerts/oncall/adjust [post]
func (a API) adjustOnCall(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input onCallAdjustment
	var ref policyRef
	if err == nil {
		err = readJSON(c, &input)
	}
	if err == nil {
		ref, err = a.service.adjustOnCall(c.Request.Context(), actor.ID, input)
	}
	writeResult(c, ref, err)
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
	if gateway == nil || gateway.Provider != "" || subtle.ConstantTimeCompare([]byte(c.GetHeader("Authorization")), []byte("Bearer "+gateway.CallbackToken)) != 1 {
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

// @Tags SiteControl
// @Summary 演练非工作时间报警策略，不保存、不发起电话
// @Security ApiKeyAuth
// @Param body body onCallRehearsal true "北京时间、报警级别、策略及模拟回执场景"
// @Success 200 {object} response.Response{data=alertMessage}
// @Router /site-control/alerts/oncall/preview [post]
func (a API) rehearseOnCall(c *gin.Context) {
	if _, err := a.actor(c, true); err != nil {
		writeResult(c, nil, err)
		return
	}
	var input onCallRehearsal
	if err := readJSON(c, &input); err != nil {
		writeResult(c, nil, err)
		return
	}
	out, err := input.run()
	writeResult(c, out, err)
}

// @Tags SiteControl
// @Summary 删除客户报警策略并停止后续拨号
// @Security ApiKeyAuth
// @Param body body policyRef true "客户及策略版本"
// @Success 200 {object} response.Response
// @Router /site-control/alerts/oncall/delete [post]
func (a API) deleteOnCall(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input policyRef
	if err == nil {
		err = readJSON(c, &input)
	}
	if err == nil {
		err = a.service.deletePolicy(c.Request.Context(), actor.ID, input)
	}
	writeResult(c, nil, err)
}

// @Tags SiteControl
// @Summary 真实拨打一个测试号码，不升级
// @Security ApiKeyAuth
// @Param body body testDialInput true "必须确认拨打电话，requestId 去重"
// @Success 200 {object} response.Response{data=testDial}
// @Router /site-control/alerts/oncall/test [post]
func (a API) testOnCall(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input testDialInput
	if err == nil {
		err = readJSON(c, &input)
	}
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	out, err := a.service.dialTest(c.Request.Context(), actor.ID, input)
	writeResult(c, out, err)
}

// @Tags SiteControl
// @Summary 查看客户最近十条测试拨号结果
// @Security ApiKeyAuth
// @Param tenantId query string true "客户 ID"
// @Success 200 {object} response.Response{data=[]testDial}
// @Router /site-control/alerts/oncall/test [get]
func (a API) getTestDials(c *gin.Context) {
	if _, err := a.actor(c, true); err != nil {
		writeResult(c, nil, err)
		return
	}
	out, err := a.service.testDials(c.Request.Context(), c.Query("tenantId"))
	writeResult(c, out, err)
}

func (a API) registerCall123Callback(engine *gin.Engine) {
	engine.GET(callbackPath, a.call123Callback)
}

// @Tags SiteControlMachine
// @Summary 接收 Call123 单轮回执，编号生成后五分钟内有效
// @Description 固定地址 GET /oncall123/callback/companyPhone!notice.act，不加 /api 前缀。只需传入 csid 和单个 answer 值。
// @Param bang path string true "固定分隔符 !" Enums(!) default(!)
// @Param csid query string true "北京时间 YYYYMMDDHHMMSS 加 6 位随机大写字母，兼容旧 15 位数字编号"
// @Param answer query string true "平台回执，区分大小写" Enums(Yes, No, Answer_Fail)
// @Success 200 {string} string "ok"
// @Failure 400
// @Failure 404
// @Failure 409
// @Failure 410
// @Failure 503
// @Router /oncall123/callback/companyPhone{bang}notice.act [get]
func (a API) call123Callback(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, answer, err := parseReceipt(c.Request.URL.RawQuery)
	if err == nil {
		err = a.service.finishReceipt(c.Request.Context(), id, answer, time.Time{})
	}
	switch {
	case errors.Is(err, ErrInvalid):
		c.Status(http.StatusBadRequest)
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.Status(http.StatusNotFound)
	case errors.Is(err, ErrConflict):
		c.Status(http.StatusConflict)
	case errors.Is(err, errReceiptExpired):
		c.Status(http.StatusGone)
	case err != nil:
		c.Status(http.StatusServiceUnavailable)
	default:
		c.String(http.StatusOK, "ok")
	}
}

// @Tags SiteControl
// @Summary 查询共享号段库、归属地及实际拨号预览
// @Security ApiKeyAuth
// @Param body body dialLookup true "phone 留空查询版本，填前七位查询号段，完整号码预览拨号"
// @Success 200 {object} response.Response{data=dialPlan}
// @Router /site-control/alerts/oncall/lookup [post]
func (a API) lookupPhone(c *gin.Context) {
	_, err := a.actor(c, true)
	var in dialLookup
	if err == nil {
		err = readJSON(c, &in)
	}
	var out dialPlan
	if err == nil {
		out, err = resolveDial(a.service.DB.WithContext(c.Request.Context()), in.Phone, in.DialMode)
	}
	writeResult(c, out, err)
}

// @Tags SiteControl
// @Summary 纠正所有客户共用的七位号段，空归属地恢复库值
// @Security ApiKeyAuth
// @Param body body phoneCorrection true "七位号段与归属地"
// @Success 200 {object} response.Response
// @Router /site-control/alerts/oncall/prefix [post]
func (a API) correctPhone(c *gin.Context) {
	actor, err := a.actor(c, true)
	var in phoneCorrection
	if err == nil {
		err = readJSON(c, &in)
	}
	if err == nil {
		err = a.service.correctPhone(c.Request.Context(), actor.ID, in)
	}
	writeResult(c, nil, err)
}

// @Tags SiteControl
// @Summary 从固定来源检查并安装新版本号段库
// @Security ApiKeyAuth
// @Success 200 {object} response.Response{data=bool}
// @Router /site-control/alerts/oncall/update [post]
func (a API) updatePhoneData(c *gin.Context) {
	actor, err := a.actor(c, true)
	changed := false
	if err == nil {
		changed, err = a.service.updatePhoneData(c.Request.Context(), actor.ID)
	}
	writeResult(c, changed, err)
}
