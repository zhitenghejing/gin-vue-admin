package sitecontrol

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func readVPNRequest(c *gin.Context, dst any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if err := c.ShouldBindJSON(dst); err != nil {
		return ErrInvalid
	}
	return nil
}

func (a API) getVPNStatus(c *gin.Context) {
	if _, err := a.actor(c, true); err != nil {
		writeResult(c, nil, err)
		return
	}
	result, err := a.service.vpnStatus(c.Request.Context(), a.vpn, c.Query("siteId"))
	writeResult(c, result, err)
}

func (a API) createVPNCode(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var request struct {
		SiteID string `json:"siteId"`
	}
	if err := readVPNRequest(c, &request); err != nil {
		writeResult(c, nil, err)
		return
	}
	result, err := a.service.issueVPNCode(c.Request.Context(), a.vpn, actor.ID, request.SiteID)
	writeResult(c, result, err)
}

func (a API) vpnEnroll(c *gin.Context) {
	var request struct {
		Code   string `json:"code"`
		CSRPEM string `json:"csrPem"`
	}
	if err := readVPNRequest(c, &request); err != nil {
		writeResult(c, nil, err)
		return
	}
	result, err := a.service.enrollVPN(c.Request.Context(), a.vpn, request.Code, request.CSRPEM)
	writeResult(c, result, err)
}

func (a API) vpnRenew(c *gin.Context) {
	var request struct {
		RenewalToken string `json:"renewalToken"`
		CSRPEM       string `json:"csrPem"`
	}
	if err := readVPNRequest(c, &request); err != nil {
		writeResult(c, nil, err)
		return
	}
	result, err := a.service.renewVPN(c.Request.Context(), a.vpn, request.RenewalToken, request.CSRPEM)
	writeResult(c, result, err)
}
