package sitecontrol

import "github.com/gin-gonic/gin"

type customerDeleteRequest struct {
	ID string `json:"id"`
}

// customerVPN godoc
// @Tags SiteControl
// @Summary 查看客户 VPN 配置及在线状态
// @Security ApiKeyAuth
// @Success 200 {object} response.Response{data=[]customerVPNBinding}
// @Router /site-control/vpn/customers [get]
func (a API) customerVPN(c *gin.Context) {
	if _, err := a.actor(c, true); err != nil {
		writeResult(c, nil, err)
		return
	}
	bindings, err := a.service.customerVPN(c.Request.Context(), a.vpn, a.enrollmentHub())
	writeResult(c, bindings, err)
}

// deleteCustomer godoc
// @Tags SiteControl
// @Summary 删除未配置 VPN 或 VPN 离线的客户
// @Security ApiKeyAuth
// @Param payload body customerDeleteRequest true "客户 UID"
// @Success 200 {object} response.Response
// @Router /site-control/tenant/delete [post]
func (a API) deleteCustomer(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var input customerDeleteRequest
	if err := readVPNRequest(c, &input); err != nil {
		writeResult(c, nil, err)
		return
	}
	writeResult(c, nil, a.service.deleteCustomer(c.Request.Context(), a.vpn, a.enrollmentHub(), actor.ID, input.ID))
}
