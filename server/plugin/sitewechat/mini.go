package sitewechat

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitechannel"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const exchangeURL = "https://api.weixin.qq.com/sns/jscode2session"

type codeInput struct {
	Code string `json:"code"`
}

func miniOK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"code": 0, "data": data, "msg": "成功"})
}

func miniError(c *gin.Context, status int, message string) {
	c.JSON(status, gin.H{"code": status, "msg": message})
}

func miniBody(c *gin.Context, target any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(target) != nil || dec.Decode(new(any)) != io.EOF {
		return ErrBinding
	}
	return nil
}

// miniLogin godoc
// @Tags SiteWechat
// @Summary 微信小程序登录
// @Param data body codeInput true "wx.login 临时代码"
// @Success 200 {object} response.Response
// @Router /site-wechat/mini/login [post]
func (e endpoint) miniLogin(c *gin.Context) {
	var input codeInput
	if miniBody(c, &input) != nil || input.Code == "" || len(input.Code) > 512 {
		miniError(c, http.StatusBadRequest, "微信登录凭证无效")
		return
	}
	query := url.Values{"appid": {e.config.MiniAppID}, "secret": {e.config.MiniSecret}, "js_code": {input.Code}, "grant_type": {"authorization_code"}}
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, exchangeURL+"?"+query.Encode(), nil)
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "微信登录暂不可用")
		return
	}
	resp, err := e.http.Do(req)
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "微信登录暂不可用")
		return
	}
	defer resp.Body.Close()
	var value struct {
		OpenID string `json:"openid"`
		Code   int    `json:"errcode"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&value) != nil || value.Code != 0 ||
		value.OpenID == "" || len(value.OpenID) > 128 {
		miniError(c, http.StatusUnauthorized, "请重新发起微信登录")
		return
	}
	personID, err := e.registry.Lookup(c.Request.Context(), sitecontrol.Mobile, e.config.MiniAppID, value.OpenID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		miniError(c, http.StatusServiceUnavailable, "账号绑定暂不可用")
		return
	}
	if personID != "" {
		if _, err := activePerson(e.registry.DB.WithContext(c.Request.Context()), personID); err != nil {
			miniError(c, http.StatusForbidden, "业务账号已停用")
			return
		}
	}
	e.issueMini(c, value.OpenID, personID, "")
}

func (e endpoint) issueMini(c *gin.Context, openID, personID, previous string) {
	token, err := secret()
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "微信会话暂不可用")
		return
	}
	now := time.Now().UTC()
	expires := now.Add(30 * time.Minute)
	if personID == "" {
		expires = now.Add(10 * time.Minute)
	}
	session := miniSession{Digest: digest(token), AppID: e.config.MiniAppID, OpenID: openID, PersonID: personID, ExpiresAt: expires}
	db := e.registry.DB.WithContext(c.Request.Context())
	err = db.Transaction(func(tx *gorm.DB) error {
		if previous != "" {
			res := tx.Delete(&miniSession{}, "digest = ? AND app_id = ? AND open_id = ?", previous, e.config.MiniAppID, openID)
			if res.Error != nil || res.RowsAffected != 1 {
				return ErrBinding
			}
		}
		return tx.Create(&session).Error
	})
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "微信会话暂不可用")
		return
	}
	miniOK(c, gin.H{"token": token, "bound": personID != "", "expiresAt": expires,
		"bindingUrl": e.config.Origin + "/api/site-wechat/bind?channel=mobile"})
}

func (e endpoint) readMini(c *gin.Context, mustBind bool) (miniSession, sitecontrol.Person, bool) {
	var session miniSession
	token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	db := e.registry.DB.WithContext(c.Request.Context())
	if !ok || len(token) != 43 ||
		db.First(&session, "digest = ? AND app_id = ? AND expires_at > ?", digest(token), e.config.MiniAppID, time.Now().UTC()).Error != nil {
		miniError(c, http.StatusUnauthorized, "小程序会话已失效")
		return session, sitecontrol.Person{}, false
	}
	if session.PersonID == "" {
		if mustBind {
			miniError(c, http.StatusForbidden, "请先绑定业务账号")
			return session, sitecontrol.Person{}, false
		}
		return session, sitecontrol.Person{}, true
	}
	personID, err := e.registry.Lookup(c.Request.Context(), sitecontrol.Mobile, e.config.MiniAppID, session.OpenID)
	if err != nil || personID != session.PersonID {
		miniError(c, http.StatusUnauthorized, "微信绑定已变更，请重新登录")
		return session, sitecontrol.Person{}, false
	}
	person, err := activePerson(db, personID)
	if err != nil {
		miniError(c, http.StatusForbidden, "业务账号已停用")
		return session, sitecontrol.Person{}, false
	}
	return session, person, true
}

// miniLink godoc
// @Tags SiteWechat
// @Summary 确认绑定业务账号
// @Param Authorization header string true "Bearer 小程序会话"
// @Param data body codeInput true "通过业务身份绑定页取得的一次性代码"
// @Success 200 {object} response.Response
// @Router /site-wechat/mini/link [post]
func (e endpoint) miniLink(c *gin.Context) {
	session, _, ok := e.readMini(c, false)
	if !ok {
		return
	}
	var input codeInput
	if miniBody(c, &input) != nil {
		miniError(c, http.StatusBadRequest, "绑定码无效")
		return
	}
	personID, err := e.registry.Redeem(c.Request.Context(), strings.TrimSpace(input.Code), sitecontrol.Mobile, e.config.MiniAppID, session.OpenID)
	if err != nil {
		miniError(c, http.StatusForbidden, "绑定码已失效、渠道不匹配或账号已绑定")
		return
	}
	e.issueMini(c, session.OpenID, personID, session.Digest)
}

// miniUnlink godoc
// @Tags SiteWechat
// @Summary 解绑微信并作废小程序会话
// @Param Authorization header string true "Bearer 小程序会话"
// @Success 200 {object} response.Response
// @Router /site-wechat/mini/unlink [post]
func (e endpoint) miniUnlink(c *gin.Context) {
	session, _, ok := e.readMini(c, true)
	if !ok {
		return
	}
	if err := e.registry.Revoke(c.Request.Context(), sitecontrol.Mobile, e.config.MiniAppID, session.OpenID); err != nil {
		miniError(c, http.StatusServiceUnavailable, "解绑暂不可用")
		return
	}
	miniOK(c, nil)
}

// miniSites godoc
// @Tags SiteWechat
// @Summary 查看小程序的已授权站点
// @Param Authorization header string true "Bearer 小程序会话"
// @Success 200 {object} response.Response{data=[]sitecontrol.MySite}
// @Router /site-wechat/mini/sites [get]
func (e endpoint) miniSites(c *gin.Context) {
	_, person, ok := e.readMini(c, true)
	if !ok {
		return
	}
	sites, err := e.control.ChannelSites(c.Request.Context(), person.ID, sitecontrol.Mobile)
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "站点列表暂不可用")
		return
	}
	miniOK(c, sites)
}

type mobileAlert struct {
	ID          int64  `json:"id"`
	RuleName    string `json:"ruleName"`
	Severity    int    `json:"severity"`
	TriggerTime int64  `json:"triggerTime"`
}

type mobileTarget struct {
	ID    int64  `json:"id"`
	Ident string `json:"ident"`
}

type resourcePage[T any] struct {
	List  []T   `json:"list"`
	Total int64 `json:"total"`
	Page  int   `json:"page"`
	Limit int   `json:"limit"`
}

// miniList godoc
// @Tags SiteWechat
// @Summary 查询已授权告警或监控对象列表
// @Param Authorization header string true "Bearer 小程序会话"
// @Param site path string true "站点 ID"
// @Param resource path string true "alerts 或 targets"
// @Param page query int false "页码"
// @Param limit query int false "每页条数"
// @Success 200 {object} response.Response
// @Router /site-wechat/mini/sites/{site}/{resource} [get]
func (e endpoint) miniList(c *gin.Context) { e.miniRead(c) }

// miniDetail godoc
// @Tags SiteWechat
// @Summary 查看已授权告警或监控对象详情
// @Param Authorization header string true "Bearer 小程序会话"
// @Param site path string true "站点 ID"
// @Param resource path string true "alerts 或 targets"
// @Param id path int true "夜莺资源 ID"
// @Success 200 {object} response.Response
// @Router /site-wechat/mini/sites/{site}/{resource}/{id} [get]
func (e endpoint) miniDetail(c *gin.Context) { e.miniRead(c) }

func (e endpoint) miniRead(c *gin.Context) {
	_, person, ok := e.readMini(c, true)
	if !ok {
		return
	}
	var id int64
	if value := c.Param("id"); value != "" {
		var err error
		id, err = strconv.ParseInt(value, 10, 64)
		if err != nil || id <= 0 {
			miniError(c, http.StatusNotFound, "资源不存在")
			return
		}
	}
	e.readResource(c, person, c.Param("site"), c.Param("resource"), id)
}

// miniAlertReference godoc
// @Tags SiteWechat
// @Summary 更换告警跳转引用为已授权详情
// @Param Authorization header string true "Bearer 小程序会话"
// @Param reference path string true "通知携带的事件引用"
// @Success 200 {object} response.Response{data=mobileAlert}
// @Router /site-wechat/mini/alert-reference/{reference} [get]
func (e endpoint) miniAlertReference(c *gin.Context) {
	_, person, ok := e.readMini(c, true)
	if !ok {
		return
	}
	var ref alertReference
	if code := c.Param("reference"); len(code) != 43 || e.registry.DB.WithContext(c.Request.Context()).First(&ref,
		"digest = ? AND person_id = ? AND expires_at > ?", digest(code), person.ID, time.Now().UTC()).Error != nil {
		miniError(c, http.StatusNotFound, "告警引用不存在或已过期")
		return
	}
	e.readResource(c, person, ref.SiteID, "alerts", ref.AlertID)
}

func (e endpoint) readResource(c *gin.Context, person sitecontrol.Person, siteID, resource string, id int64) {
	if resource != "alerts" && resource != "targets" {
		miniError(c, http.StatusNotFound, "资源不存在")
		return
	}
	site, grant, err := e.control.ChannelSite(c.Request.Context(), person.ID, siteID, sitecontrol.Mobile)
	if err != nil {
		if errors.Is(err, sitecontrol.ErrUnavailable) {
			miniError(c, http.StatusServiceUnavailable, "站点暂不可用，请稍后重试")
		} else {
			miniError(c, http.StatusForbidden, "没有本站点的小程序访问权限")
		}
		return
	}
	path := "/site/v17/machine/mobile/" + resource
	query := url.Values{}
	var result any
	if id > 0 {
		path += "/" + strconv.FormatInt(id, 10)
		if resource == "alerts" {
			result = new(mobileAlert)
		} else {
			result = new(mobileTarget)
		}
	} else {
		for _, key := range []string{"page", "limit"} {
			if value := c.Query(key); value != "" {
				n, err := strconv.Atoi(value)
				if err != nil || n < 1 || n > 1000 || key == "limit" && n > 100 {
					miniError(c, http.StatusBadRequest, "分页参数无效")
					return
				}
				query.Set(key, strconv.Itoa(n))
			}
		}
		if resource == "alerts" {
			result = new(resourcePage[mobileAlert])
		} else {
			result = new(resourcePage[mobileTarget])
		}
	}
	if err := e.sites.Call(c.Request.Context(), site, grant, person, http.MethodGet, path, query, nil, result); err != nil {
		var failure sitechannel.ResponseError
		if errors.As(err, &failure) && (failure.Status() == http.StatusForbidden || failure.Status() == http.StatusNotFound) {
			miniError(c, http.StatusNotFound, "资源不存在或已无权限")
		} else {
			miniError(c, http.StatusServiceUnavailable, "站点暂不可用，请稍后重试")
		}
		return
	}
	miniOK(c, result)
}
