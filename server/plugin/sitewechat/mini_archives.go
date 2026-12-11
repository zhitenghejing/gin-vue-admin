package sitewechat

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitechannel"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/gin-gonic/gin"
)

// miniArchives godoc
// @Tags SiteWechat
// @Summary 分页查询已授权站点的巡检、培训和故障报告
// @Param Authorization header string true "Bearer 小程序会话"
// @Param site path string true "站点 ID"
// @Param category path string true "inspection、training 或 incident"
// @Param page query int false "页码"
// @Param limit query int false "每页条数"
// @Success 200 {object} response.Response
// @Router /site-wechat/mini/sites/{site}/archives/{category} [get]
func (e endpoint) miniArchives(c *gin.Context) {
	_, person, ok := e.readMini(c)
	if !ok {
		return
	}
	category := c.Param("category")
	switch category {
	case "inspection", "training", "incident":
	default:
		miniError(c, http.StatusNotFound, "未找到对应档案栏目")
		return
	}
	path := "/site/v17/machine/mobile/archives/" + category
	for _, part := range []struct{ param, prefix string }{{"id", "/"}, {"file", "/files/"}} {
		if raw := c.Param(part.param); raw != "" {
			value, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || value <= 0 {
				miniError(c, http.StatusNotFound, "档案或附件不存在")
				return
			}
			path += part.prefix + strconv.FormatInt(value, 10)
		}
	}
	ctx := c.Request.Context()
	site, grant, err := e.control.ChannelSite(ctx, person.ID, c.Param("site"), sitecontrol.Mobile)
	if err != nil {
		if errors.Is(err, sitecontrol.ErrUnavailable) {
			miniError(c, http.StatusServiceUnavailable, "站点档案暂不可用")
		} else {
			miniError(c, http.StatusForbidden, "没有本站点的小程序访问权限")
		}
		return
	}
	if c.Param("file") != "" {
		e.miniArchiveAttachment(c, site, grant, person, path)
		return
	}
	query := url.Values{}
	for _, key := range []string{"page", "limit"} {
		if raw := c.Query(key); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value <= 0 || value > 1000 || key == "limit" && value > 100 {
				miniError(c, http.StatusBadRequest, "档案分页参数无效")
				return
			}
			query.Set(key, strconv.Itoa(value))
		}
	}
	var data json.RawMessage
	if err := e.sites.Call(ctx, site, grant, person, http.MethodGet, path, query, nil, &data); err != nil {
		miniArchiveError(c, err)
		return
	}
	miniOK(c, data)
}

// miniArchiveDetail godoc
// @Tags SiteWechat
// @Summary 读取报告详情和当前附件清单
// @Param Authorization header string true "Bearer 小程序会话"
// @Param site path string true "站点 ID"
// @Param category path string true "inspection、training 或 incident"
// @Param id path int true "报告 ID"
// @Success 200 {object} response.Response
// @Router /site-wechat/mini/sites/{site}/archives/{category}/{id} [get]
func (e endpoint) miniArchiveDetail(c *gin.Context) { e.miniArchives(c) }

// miniArchiveFile godoc
// @Tags SiteWechat
// @Summary 下载报告当前版本的附件
// @Param Authorization header string true "Bearer 小程序会话"
// @Param site path string true "站点 ID"
// @Param category path string true "inspection、training 或 incident"
// @Param id path int true "报告 ID"
// @Param file path int true "附件 ID"
// @Success 200 {file} file
// @Router /site-wechat/mini/sites/{site}/archives/{category}/{id}/files/{file} [get]
func (e endpoint) miniArchiveFile(c *gin.Context) { e.miniArchives(c) }

func (e endpoint) miniArchiveAttachment(c *gin.Context, site sitecontrol.Site, grant sitecontrol.Grant, person sitecontrol.Person, path string) {
	res, err := e.sites.OpenArchiveFile(c.Request.Context(), site, grant, person, path)
	if err != nil {
		miniArchiveError(c, err)
		return
	}
	defer res.Body.Close()
	contentType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	switch contentType {
	case "application/pdf", "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
	default:
		miniError(c, http.StatusUnsupportedMediaType, "此附件格式暂不支持预览")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.DataFromReader(http.StatusOK, res.ContentLength, contentType,
		io.LimitReader(res.Body, res.ContentLength), map[string]string{"Content-Disposition": res.Header.Get("Content-Disposition")})
}

func miniArchiveError(c *gin.Context, err error) {
	var failure sitechannel.ResponseError
	if errors.As(err, &failure) && (failure.Status() == http.StatusNotFound || failure.Status() == http.StatusForbidden) {
		miniError(c, failure.Status(), "档案或附件不存在，或当前账号没有读取权限")
		return
	}
	miniError(c, http.StatusServiceUnavailable, "站点档案暂不可用")
}
