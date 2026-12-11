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
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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

const miniSessionTTL = 30 * time.Minute

type miniLoginResult struct {
	Token         string    `json:"token,omitempty"`
	Bound         bool      `json:"bound"`
	Authenticated bool      `json:"authenticated"`
	WechatBound   bool      `json:"wechatBound"`
	Username      string    `json:"username,omitempty"`
	Method        string    `json:"method,omitempty"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

// miniLogin godoc
// @Tags SiteWechat
// @Summary 微信免密登录或提示首次使用账号登录
// @Param data body codeInput true "wx.login 临时代码"
// @Success 200 {object} response.Response{data=miniLoginResult}
// @Router /site-wechat/mini/login [post]
func (e endpoint) miniLogin(c *gin.Context) {
	openID, ok := e.miniOpenID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	db := e.registry.DB.WithContext(ctx)
	var link miniIdentityBinding
	err := db.First(&link, "app_id = ? AND open_id = ?", e.config.MiniAppID, openID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		miniOK(c, miniLoginResult{})
		return
	}
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "微信绑定暂不可用")
		return
	}
	username, credentialTag, err := e.miniIdentity(ctx, link.Issuer, link.Subject)
	if err != nil {
		miniError(c, http.StatusForbidden, "账号当前不可用，请联系管理员")
		return
	}
	var session miniLoginResult
	err = db.Transaction(func(tx *gorm.DB) error {
		var current miniIdentityBinding
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current,
			"app_id = ? AND open_id = ? AND issuer = ? AND subject = ?", link.AppID, link.OpenID, link.Issuer, link.Subject).Error; err != nil {
			return err
		}
		var err error
		session, err = e.createMiniSession(tx, link.Issuer, link.Subject, openID, credentialTag, false)
		return err
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		miniOK(c, miniLoginResult{})
		return
	}
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "小程序会话暂不可用")
		return
	}
	session.Bound, session.WechatBound, session.Username = true, true, username
	miniOK(c, session)
}

func (e endpoint) miniOpenID(c *gin.Context) (string, bool) {
	if e.config.MiniSecret == "" {
		miniError(c, http.StatusServiceUnavailable, "微信登录尚未配置，请使用账号密码登录")
		return "", false
	}
	var input codeInput
	if miniBody(c, &input) != nil || input.Code == "" || len(input.Code) > 512 {
		miniError(c, http.StatusBadRequest, "微信登录凭证无效")
		return "", false
	}
	query := url.Values{"appid": {e.config.MiniAppID}, "secret": {e.config.MiniSecret}, "js_code": {input.Code}, "grant_type": {"authorization_code"}}
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, exchangeURL+"?"+query.Encode(), nil)
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "微信登录暂不可用")
		return "", false
	}
	resp, err := e.http.Do(req)
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "微信登录暂不可用")
		return "", false
	}
	defer resp.Body.Close()
	var value struct {
		OpenID string `json:"openid"`
		Code   int    `json:"errcode"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&value) != nil || value.Code != 0 ||
		value.OpenID == "" || len(value.OpenID) > 128 {
		miniError(c, http.StatusUnauthorized, "请重新发起微信登录")
		return "", false
	}
	return value.OpenID, true
}

func linkedPerson(db *gorm.DB, issuer, subject string) (sitecontrol.Person, error) {
	var person sitecontrol.Person
	err := db.First(&person, "issuer = ? AND subject = ? AND active = ?", issuer, subject, true).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return person, err
}

func (e endpoint) createMiniSession(db *gorm.DB, issuer, subject, openID, credentialTag string, sso bool) (miniLoginResult, error) {
	token, err := secret()
	if err != nil {
		return miniLoginResult{}, err
	}
	person, err := linkedPerson(db, issuer, subject)
	if err != nil {
		return miniLoginResult{}, err
	}
	now := time.Now().UTC()
	session := miniSession{Digest: digest(token), AppID: e.config.MiniAppID, Issuer: issuer, Subject: subject, OpenID: openID,
		PersonID: person.ID, PersonVersion: person.SessionVersion, SSO: sso, CredentialTag: credentialTag, ExpiresAt: now.Add(miniSessionTTL)}
	if err := db.Create(&session).Error; err != nil {
		return miniLoginResult{}, err
	}
	method := "wechat"
	if sso {
		method = "sso"
		if issuer == e.localIssuer() {
			method = "local"
		}
	}
	return miniLoginResult{Token: token, Authenticated: true, ExpiresAt: session.ExpiresAt, Method: method}, nil
}

func (e endpoint) readMini(c *gin.Context) (miniSession, sitecontrol.Person, bool) {
	var session miniSession
	token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	ctx := c.Request.Context()
	db := e.registry.DB.WithContext(ctx)
	if !ok || len(token) != 43 ||
		db.First(&session, "digest = ? AND app_id = ? AND expires_at > ?", digest(token), e.config.MiniAppID, time.Now().UTC()).Error != nil ||
		session.Subject == "" || (session.SSO && session.Issuer == e.config.Issuer && !e.config.EnableSSO) {
		miniError(c, http.StatusUnauthorized, "小程序会话已失效")
		return session, sitecontrol.Person{}, false
	}
	if !session.SSO {
		var link miniIdentityBinding
		if db.First(&link, "app_id = ? AND open_id = ? AND issuer = ? AND subject = ?", session.AppID, session.OpenID, session.Issuer, session.Subject).Error != nil {
			miniError(c, http.StatusUnauthorized, "微信绑定已变更，请重新登录")
			return session, sitecontrol.Person{}, false
		}
	}
	_, credentialTag, err := e.miniIdentity(ctx, session.Issuer, session.Subject)
	if err != nil {
		if errors.Is(err, system.ErrIdentityDenied) {
			miniError(c, http.StatusUnauthorized, "账号当前不可用，请联系管理员")
		} else {
			miniError(c, http.StatusServiceUnavailable, "身份服务暂不可用")
		}
		return session, sitecontrol.Person{}, false
	}
	if credentialTag != session.CredentialTag {
		miniError(c, http.StatusUnauthorized, "小程序会话已失效")
		return session, sitecontrol.Person{}, false
	}
	person, err := linkedPerson(db, session.Issuer, session.Subject)
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "业务权限暂不可用")
		return session, sitecontrol.Person{}, false
	}
	if session.PersonID != "" && (person.ID != session.PersonID || person.SessionVersion != session.PersonVersion) {
		miniError(c, http.StatusUnauthorized, "小程序会话已失效")
		return session, sitecontrol.Person{}, false
	}
	return session, person, true
}

func (e endpoint) miniBindingSession(c *gin.Context) (miniSession, bool) {
	session, _, ok := e.readMini(c)
	if !ok {
		return session, false
	}
	if !session.SSO || time.Until(session.ExpiresAt) <= miniSessionTTL-miniLoginTTL {
		miniError(c, http.StatusForbidden, "请先重新验证账号密码，再操作微信绑定")
		return session, false
	}
	return session, true
}

// miniLink godoc
// @Tags SiteWechat
// @Summary 将当前微信绑定到刚完成账号登录的用户
// @Param Authorization header string true "Bearer 新签发的账号登录会话"
// @Param data body codeInput true "新的 wx.login 临时代码"
// @Success 200 {object} response.Response
// @Failure 409 {object} response.Response
// @Router /site-wechat/mini/link [post]
func (e endpoint) miniLink(c *gin.Context) {
	session, ok := e.miniBindingSession(c)
	if !ok {
		return
	}
	openID, ok := e.miniOpenID(c)
	if !ok {
		return
	}
	err := e.registry.linkMiniIdentity(c.Request.Context(), session, openID)
	if errors.Is(err, ErrBinding) {
		miniError(c, http.StatusConflict, "账号或微信已有绑定，请先解除原绑定")
		return
	}
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "微信绑定暂不可用")
		return
	}
	miniOK(c, gin.H{"wechatBound": true})
}

// miniUnlink godoc
// @Tags SiteWechat
// @Summary 重新验证账号密码后解绑微信并撤销微信会话
// @Param Authorization header string true "Bearer 新签发的账号登录会话"
// @Success 200 {object} response.Response
// @Router /site-wechat/mini/unlink [post]
func (e endpoint) miniUnlink(c *gin.Context) {
	session, ok := e.miniBindingSession(c)
	if !ok {
		return
	}
	if err := e.registry.unlinkMiniIdentity(c.Request.Context(), session); err != nil {
		miniError(c, http.StatusServiceUnavailable, "解绑暂不可用")
		return
	}
	miniOK(c, gin.H{"wechatBound": false})
}

// miniLogout godoc
// @Tags SiteWechat
// @Summary 退出当前小程序会话
// @Param Authorization header string true "Bearer 小程序会话"
// @Success 200 {object} response.Response
// @Router /site-wechat/mini/logout [post]
func (e endpoint) miniLogout(c *gin.Context) {
	token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	if !ok || len(token) != 43 {
		miniError(c, http.StatusUnauthorized, "小程序会话已失效")
		return
	}
	if err := e.registry.DB.WithContext(c.Request.Context()).Delete(&miniSession{}, "digest = ? AND app_id = ?", digest(token), e.config.MiniAppID).Error; err != nil {
		miniError(c, http.StatusServiceUnavailable, "暂时无法退出登录")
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
	_, person, ok := e.readMini(c)
	if !ok {
		return
	}
	if person.ID == "" {
		miniOK(c, []sitecontrol.MySite{})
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
	_, person, ok := e.readMini(c)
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
	_, person, ok := e.readMini(c)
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
	if person.ID == "" {
		miniError(c, http.StatusForbidden, "没有本站点的小程序访问权限")
		return
	}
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
