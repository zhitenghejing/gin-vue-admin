package sitewechat

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitechannel"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// miniInventory godoc
// @Tags SiteWechat
// @Summary 查询站点设备档案、机柜目录和设备告警
// @Param Authorization header string true "Bearer 小程序会话"
// @Param site path string true "站点 ID"
// @Param section path string true "access、devices、catalog 或 rack-alerts"
// @Param cursor query string false "devices 下一页游标"
// @Success 200 {object} response.Response
// @Router /site-wechat/mini/sites/{site}/cmdb/{section} [get]
func (e endpoint) miniInventory(c *gin.Context) {
	_, person, ok := e.readMini(c)
	if !ok {
		return
	}
	section := c.Param("section")
	switch section {
	case "access", "devices", "catalog", "rack-alerts":
	default:
		miniError(c, http.StatusNotFound, "未知的设备档案资源")
		return
	}
	query := url.Values{}
	if cursor := c.Query("cursor"); cursor != "" {
		if _, err := uuid.Parse(cursor); section != "devices" || err != nil || len(cursor) != 36 {
			miniError(c, http.StatusBadRequest, "设备分页参数无效")
			return
		}
		query.Set("cursor", cursor)
	}
	if person.ID == "" {
		miniError(c, http.StatusForbidden, "没有本站点的小程序访问权限")
		return
	}
	site, grant, err := e.control.ChannelSite(c.Request.Context(), person.ID, c.Param("site"), sitecontrol.Mobile)
	if err != nil {
		if errors.Is(err, sitecontrol.ErrUnavailable) {
			miniError(c, http.StatusServiceUnavailable, "站点暂不可用，请稍后重试")
		} else {
			miniError(c, http.StatusForbidden, "没有本站点的小程序访问权限")
		}
		return
	}
	var data json.RawMessage
	const path = "/site/v17/machine/mobile/cmdb/"
	if err := e.sites.Call(c.Request.Context(), site, grant, person, http.MethodGet, path+section, query, nil, &data); err != nil {
		var failure sitechannel.ResponseError
		if errors.As(err, &failure) && failure.Status() == http.StatusForbidden {
			miniError(c, http.StatusForbidden, "夜莺账号缺少所需的设备档案或告警查看权限")
		} else {
			miniError(c, http.StatusServiceUnavailable, "站点设备档案暂不可用")
		}
		return
	}
	miniOK(c, data)
}
