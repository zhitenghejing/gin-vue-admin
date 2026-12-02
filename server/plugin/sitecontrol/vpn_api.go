package sitecontrol

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

type vpnCodeRequest struct {
	SiteID string `json:"siteId"`
}

type vpnEnrollRequest struct {
	Code           string `json:"code"`
	ExpectedSiteID string `json:"expectedSiteId,omitempty"`
	CSRPEM         string `json:"csrPem"`
}

type vpnRenewRequest struct {
	RenewalToken string `json:"renewalToken"`
	CSRPEM       string `json:"csrPem"`
}

func readVPNRequest(c *gin.Context, dst any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if err := c.ShouldBindJSON(dst); err != nil {
		return ErrInvalid
	}
	return nil
}

// getVPNStatus godoc
// @Tags SiteControl
// @Summary 查看站点 VPN 签发和就绪状态
// @Security ApiKeyAuth
// @Param siteId query string true "站点 ID"
// @Success 200 {object} response.Response{data=vpnStatus}
// @Failure 401 {object} response.Response
// @Router /site-control/vpn/status [get]
func (a API) getVPNStatus(c *gin.Context) {
	if _, err := a.actor(c, true); err != nil {
		writeResult(c, nil, err)
		return
	}
	result, err := a.service.vpnStatus(c.Request.Context(), a.vpn, c.Query("siteId"))
	writeResult(c, result, err)
}

// createVPNCode godoc
// @Tags SiteControl
// @Summary 授权管理员为站点生成一次性 VPN 接入码
// @Security ApiKeyAuth
// @Param payload body vpnCodeRequest true "已登记的站点"
// @Success 200 {object} response.Response{data=vpnCode}
// @Failure 401 {object} response.Response
// @Router /site-control/vpn/code [post]
func (a API) createVPNCode(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var request vpnCodeRequest
	if err := readVPNRequest(c, &request); err != nil {
		writeResult(c, nil, err)
		return
	}
	result, err := a.service.issueVPNCode(c.Request.Context(), a.vpn, actor.ID, request.SiteID)
	writeResult(c, result, err)
}

// vpnEnroll godoc
// @Tags SiteControl
// @Summary 站点连接服务凭一次性接入码和 CSR 领取 VPN 配置
// @Param payload body vpnEnrollRequest true "站点配对凭证，已知站点 ID 时须匹配"
// @Success 200 {object} response.Response{data=vpnProfile}
// @Router /site-vpn/enroll [post]
func (a API) vpnEnroll(c *gin.Context) {
	var request vpnEnrollRequest
	if err := readVPNRequest(c, &request); err != nil {
		writeResult(c, nil, err)
		return
	}
	result, err := a.service.enrollVPN(c.Request.Context(), a.vpn, request.Code, request.ExpectedSiteID, request.CSRPEM)
	writeResult(c, result, err)
}

// vpnRenew godoc
// @Tags SiteControl
// @Summary 站点连接服务凭本站续期令牌及原密钥的 CSR 续签 VPN 证书
// @Param payload body vpnRenewRequest true "站点续期凭证"
// @Success 200 {object} response.Response{data=vpnProfile}
// @Router /site-vpn/renew [post]
func (a API) vpnRenew(c *gin.Context) {
	var request vpnRenewRequest
	if err := readVPNRequest(c, &request); err != nil {
		writeResult(c, nil, err)
		return
	}
	result, err := a.service.renewVPN(c.Request.Context(), a.vpn, request.RenewalToken, request.CSRPEM)
	writeResult(c, result, err)
}
