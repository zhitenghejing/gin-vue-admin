package sitecontrol

import (
	"maps"
	"slices"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type vpnHubSaveRequest struct {
	vpnHubSettings
	Revision string `json:"revision"`
}

type vpnHubDisconnectRequest struct {
	Session string `json:"session"`
}

type vpnServerSelectRequest struct {
	ProfileID  string `json:"profileId"`
	PreviousID string `json:"previousId"`
}

// getVPNHub godoc
// @Tags SiteControl
// @Summary 查看 OpenVPN 配置文件和在线客户端
// @Security ApiKeyAuth
// @Success 200 {object} response.Response{data=vpnHubOverview}
// @Router /site-control/vpn/hub [get]
func (a API) getVPNHub(c *gin.Context) {
	if _, err := a.actor(c, true); err != nil {
		writeResult(c, nil, err)
		return
	}
	var value vpnHubOverview
	var err error
	if a.vpnServers != nil {
		value, err = a.vpnServers.overview(c.Request.Context(), a.service.DB)
		if err == nil && value.Connection.SelectedID != a.vpnServers.enrollmentID {
			writeResult(c, value, nil)
			return
		}
	} else {
		value, err = a.hub.overview(c.Request.Context())
	}
	if err == nil && (value.Enabled || a.vpnServers != nil) && a.vpn != nil {
		staticSites, configErr := a.vpn.activeStaticSites()
		if configErr != nil {
			writeResult(c, nil, configErr)
			return
		}
		value.Enrollment = &vpnHubEnrollment{
			RemoteHost: a.vpn.RemoteHost, RemotePort: a.vpn.RemotePort, Protocol: a.vpn.Protocol,
			SiteIDs: slices.Sorted(maps.Keys(staticSites)), SiteAddresses: staticSites,
		}
		if a.vpn.managed != nil {
			value.Enrollment.ManagedSubnet = a.vpn.managed.subnet.String()
			if a.vpn.managed.pool.IsValid() {
				value.Enrollment.ManagedPool = a.vpn.managed.pool.String()
			}
			err = a.service.DB.WithContext(c.Request.Context()).Order("name,id").Find(&value.Enrollment.ManagedSites).Error
		}
	}
	writeResult(c, value, err)
}

// selectVPNServer godoc
// @Tags SiteControl
// @Summary 测试并保存共享 OpenVPN 服务端连接
// @Security ApiKeyAuth
// @Param payload body vpnServerSelectRequest true "目标服务端和页面当前选项"
// @Success 200 {object} response.Response
// @Router /site-control/vpn/hub/server [post]
func (a API) selectVPNServer(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var input vpnServerSelectRequest
	if err = readVPNRequest(c, &input); err != nil {
		writeResult(c, nil, err)
		return
	}
	writeResult(c, nil, a.vpnServers.selectProfile(c.Request.Context(), a.service.DB, actor.ID, input.ProfileID, input.PreviousID))
}

// saveVPNHub godoc
// @Tags SiteControl
// @Summary 保存并应用 OpenVPN 运行设置
// @Security ApiKeyAuth
// @Param payload body vpnHubSaveRequest true "运行设置和配置版本"
// @Success 200 {object} response.Response{data=vpnHubConfig}
// @Router /site-control/vpn/hub [post]
func (a API) saveVPNHub(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var input vpnHubSaveRequest
	if err = readVPNRequest(c, &input); err != nil {
		writeResult(c, nil, err)
		return
	}
	value, err := a.hub.save(c.Request.Context(), input.Revision, input.vpnHubSettings)
	if err == nil {
		a.auditVPNHub(Audit{ActorID: actor.ID, Action: "vpn.hub.config", RequestID: value.Revision[:32]})
	}
	writeResult(c, value, err)
}

// disconnectVPNHub godoc
// @Tags SiteControl
// @Summary 断开指定 OpenVPN 客户端会话
// @Security ApiKeyAuth
// @Param payload body vpnHubDisconnectRequest true "在线会话标识"
// @Success 200 {object} response.Response
// @Router /site-control/vpn/hub/disconnect [post]
func (a API) disconnectVPNHub(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var input vpnHubDisconnectRequest
	if err = readVPNRequest(c, &input); err != nil {
		writeResult(c, nil, err)
		return
	}
	client, err := a.hub.disconnect(c.Request.Context(), input.Session)
	if err == nil {
		a.auditVPNHub(Audit{ActorID: actor.ID, Action: "vpn.hub.disconnect", RequestID: client.Session[:32]})
	}
	writeResult(c, nil, err)
}

func (a API) auditVPNHub(event Audit) {
	if err := recordAudit(a.service.DB, event); err != nil {
		zap.L().Error("VPN hub audit write failed", zap.Error(err), zap.String("action", event.Action))
	}
}

func (a API) enrollmentHub() *vpnHub {
	if a.vpnServers != nil {
		return a.vpnServers.hubs[a.vpnServers.enrollmentID]
	}
	return a.hub
}

// createVPNHubSite godoc
// @Tags SiteControl
// @Summary 登记 VPN 站点并保留固定隧道地址
// @Security ApiKeyAuth
// @Param payload body vpnManagedSiteRequest true "客户 UID、固定隧道地址与备注"
// @Success 200 {object} response.Response{data=vpnManagedSite}
// @Router /site-control/vpn/hub/sites [post]
func (a API) createVPNHubSite(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var input vpnManagedSiteRequest
	if err = readVPNRequest(c, &input); err != nil {
		writeResult(c, nil, err)
		return
	}
	value, err := a.service.createVPNManagedSite(c.Request.Context(), a.vpn, actor.ID, input)
	writeResult(c, value, err)
}

// deleteVPNHubSite godoc
// @Tags SiteControl
// @Summary 移除站点 VPN 接入、失效接入凭据并断开在线会话
// @Security ApiKeyAuth
// @Param payload body vpnCodeRequest true "VPN 站点 ID"
// @Success 200 {object} response.Response
// @Router /site-control/vpn/hub/sites/delete [post]
func (a API) deleteVPNHubSite(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil {
		writeResult(c, nil, err)
		return
	}
	var input vpnCodeRequest
	if err = readVPNRequest(c, &input); err != nil {
		writeResult(c, nil, err)
		return
	}
	writeResult(c, nil, a.service.removeVPNHubSite(c.Request.Context(), a.vpn, a.enrollmentHub(), actor.ID, input.SiteID))
}
