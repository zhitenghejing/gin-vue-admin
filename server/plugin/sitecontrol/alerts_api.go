package sitecontrol

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type alertReadRequest struct {
	IDs []string `json:"ids"`
}

type alertTokenResult struct {
	Token string `json:"token"`
}

type alertIngestError struct {
	Error string `json:"error"`
}

type alertListenerKey struct{}

// WithAlertListener marks a private listener in process, independent of any
// forwarded headers. This metadata never authorizes the sender.
func WithAlertListener(r *http.Request, vpn bool) *http.Request {
	name := "machine"
	if vpn {
		name = "vpn"
	}
	return r.WithContext(context.WithValue(r.Context(), alertListenerKey{}, name))
}

// AlertIngress identifies the listener handling this delivery.
func AlertIngress(ctx context.Context) string {
	if name, ok := ctx.Value(alertListenerKey{}).(string); ok {
		return name
	}
	return "public"
}

func (a API) alertSource(r *http.Request) (alertSender, error) {
	auth := r.Header.Values("Authorization")
	var secret string
	if len(auth) > 0 {
		scheme, token, _ := strings.Cut(auth[0], " ")
		if len(auth) != 1 || !strings.EqualFold(scheme, "Bearer") || token == "" {
			return alertSender{}, ErrDenied
		}
		secret = token
	}
	var verified *Site
	if r.TLS != nil && len(r.TLS.VerifiedChains) > 0 {
		site, err := a.service.AuthenticateSite(r, false)
		if err != nil {
			return alertSender{}, err
		}
		verified = &site
	}
	return a.service.resolveAlertSender(r.Context(), a.vpn, secret, verified)
}

// ingestAlert godoc
// @Tags SiteControlMachine
// @Summary 接收夜莺原生 Webhook 的 1、2 级故障及恢复事件
// @Description 公网 HTTPS 和 VPN 隧道 HTTP 共用站点上报密钥。私有 TLS 监听器也可用已验证的站点代理证书，双凭据须对应同一站点。重复上报和超出级别范围的事件返回 204。
// @Accept json
// @Produce json
// @Param Authorization header string false "Bearer <上报密钥>"
// @Param body body nightingaleAlert true "夜莺 Webhook 事件"
// @Success 204
// @Failure 400 {object} alertIngestError
// @Failure 401 {object} alertIngestError
// @Failure 503 {object} alertIngestError
// @Router /site-control/alerts/ingest [post]
func (a API) ingestAlert(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	sender, err := a.alertSource(c.Request)
	switch {
	case errors.Is(err, ErrDenied), errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusUnauthorized, alertIngestError{Error: "站点报警凭据无效"})
		return
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, alertIngestError{Error: "报警接收暂不可用"})
		return
	}
	var event nightingaleAlert
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	if err := c.ShouldBindJSON(&event); err != nil || event.Severity < 1 {
		c.JSON(http.StatusBadRequest, alertIngestError{Error: "夜莺报警格式无效"})
		return
	}
	if event.Severity > 2 {
		c.Status(http.StatusNoContent)
		return
	}
	message, err := event.message(sender.SiteID, sender.Tenant)
	if err != nil {
		c.JSON(http.StatusBadRequest, alertIngestError{Error: "报警标识、故障时间或规则名称无效"})
		return
	}
	message.SiteName, message.legacyVPNID = sender.Name, sender.VPNID
	message.FirstIngress = AlertIngress(c.Request.Context())
	message.LastIngress = message.FirstIngress
	if err := a.service.saveAlert(c.Request.Context(), message); err != nil {
		c.JSON(http.StatusServiceUnavailable, alertIngestError{Error: "报警保存暂不可用"})
		return
	}
	c.Status(http.StatusNoContent)
}

// listAlerts godoc
// @Tags SiteControl
// @Summary 分页查询报警消息
// @Description 操作员查看全部；明确授权的公司会话仅查看当前有效派工客户的报警（只读），分页总数使用相同范围。
// @Security ApiKeyAuth
// @Param q query string false "客户、站点、设备、规则或报警内容"
// @Param severity query int false "1 或 2，省略时查询所有级别"
// @Param status query string false "firing 或 recovered"
// @Param read query string false "unread 或 read"
// @Param from query int false "报警起始时间，Unix 秒，包含"
// @Param to query int false "报警结束时间，Unix 秒，不包含"
// @Param page query int false "页码" default(1)
// @Param pageSize query int false "每页条数，上限 100" default(20)
// @Success 200 {object} response.Response{data=alertPage}
// @Failure 401 {object} response.Response
// @Router /site-control/alerts [get]
func (a API) listAlerts(c *gin.Context) {
	actor, err := a.alertViewer(c)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var query alertQuery
	if c.ShouldBindQuery(&query) != nil {
		writeResult(c, nil, ErrInvalid)
		return
	}
	if !a.admins.allows(actor.ID, actor.authorityID) {
		query.actor = &actor
	}
	rows, err := a.service.alerts(c.Request.Context(), query)
	writeResult(c, rows, err)
}

// readAlerts godoc
// @Tags SiteControl
// @Summary 批量标记报警已读
// @Security ApiKeyAuth
// @Param body body alertReadRequest true "报警 ID 列表，最多 100 条"
// @Success 200 {object} response.Response
// @Router /site-control/alerts/read [post]
func (a API) readAlerts(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var input alertReadRequest
	if err := readVPNRequest(c, &input); err != nil {
		writeResult(c, nil, err)
		return
	}
	writeResult(c, nil, a.service.markAlertsRead(c.Request.Context(), actor.ID, input.IDs))
}

// saveAlertHandling godoc
// @Tags SiteControl
// @Summary 保存报警处理记录
// @Security ApiKeyAuth
// @Param body body alertHandling true "报警 ID 和处理记录"
// @Success 200 {object} response.Response
// @Router /site-control/alerts/handling [post]
func (a API) saveAlertHandling(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var input alertHandling
	if err := readJSON(c, &input); err != nil {
		writeResult(c, nil, err)
		return
	}
	claims := utils.GetUserInfo(c)
	name := alertText(255, claims.NickName, claims.Username)
	writeResult(c, nil, a.service.handleAlert(c.Request.Context(), actor.ID, name, input))
}

// rotateAlertToken godoc
// @Tags SiteControl
// @Summary 签发业务站点或客户 VPN 的报警上报密钥并撤销上一个密钥
// @Security ApiKeyAuth
// @Param body body vpnCodeRequest true "业务站点或已关联客户的 VPN 配置 ID"
// @Success 200 {object} response.Response{data=alertTokenResult}
// @Router /site-control/alerts/token [post]
func (a API) rotateAlertToken(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var input vpnCodeRequest
	if err := readVPNRequest(c, &input); err != nil {
		writeResult(c, nil, err)
		return
	}
	token, err := a.service.issueAlertToken(c.Request.Context(), a.vpn, actor.ID, input.SiteID)
	writeResult(c, alertTokenResult{Token: token}, err)
}
