package system

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	request "github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	result "github.com/flipped-aurora/gin-vue-admin/server/model/system/response"
	services "github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
)

type IdentityApi struct{}

const identityRefreshCookie = "gva_identity_refresh"
const identityReauthCookie = "gva_identity_reauth"
const identityBrowserCookiePrefix = "gva_oidc_browser_"

func identityBrowserCookieName(state string) string {
	if len(state) != base64.RawURLEncoding.EncodedLen(32) {
		return ""
	}
	value, err := base64.RawURLEncoding.Strict().DecodeString(state)
	if err != nil || len(value) != 32 {
		return ""
	}
	return identityBrowserCookiePrefix + state
}

func identityFailure(c *gin.Context, err error) {
	if errors.Is(err, services.ErrIdentityNotEnrolled) {
		c.JSON(http.StatusForbidden, response.Response{Code: response.ERROR, Msg: err.Error()})
		return
	}
	if errors.Is(err, services.ErrIdentityDefaultRole) {
		c.JSON(http.StatusServiceUnavailable, response.Response{Code: response.ERROR, Msg: err.Error()})
		return
	}

	if errors.Is(err, services.ErrIdentityRefreshBusy) {
		c.JSON(http.StatusConflict, response.Response{Code: response.ERROR, Msg: "登录态正在刷新，请稍后重试"})
		return
	}
	if errors.Is(err, services.ErrIdentityDenied) {
		response.NoAuth("身份或登录状态无效", c)
		return
	}
	c.JSON(http.StatusServiceUnavailable, response.Response{Code: response.ERROR, Data: nil, Msg: "统一身份服务暂不可用，请联系管理员"})
}

func identityNavigationFailure(c *gin.Context, err error) {
	cfg := global.GVA_CONFIG.Identity
	if cfg.Enabled && c.NegotiateFormat(gin.MIMEJSON, gin.MIMEHTML) == gin.MIMEHTML {
		if page, parseErr := url.Parse(cfg.FrontendURL); parseErr == nil && page.Host != "" && page.User == nil &&
			(page.Scheme == "https" || page.Scheme == "http" && cfg.AllowsHTTPHost(page.Hostname())) {
			// The retry page waits for user input. The normal login route redirects immediately.
			route := "/auth/callback?failed=1"
			if !errors.Is(err, services.ErrIdentityDenied) && !errors.Is(err, services.ErrIdentityNotEnrolled) {
				route += "&reason=unavailable"
			}
			page.Fragment, page.RawFragment = route, ""
			c.Header("Cache-Control", "no-store")
			c.Header("Referrer-Policy", "no-referrer")
			c.Redirect(http.StatusFound, page.String())
			return
		}
	}
	identityFailure(c, err)
}
func identityCookie(c *gin.Context, name, value string, age int) {
	c.SetSameSite(http.SameSiteLaxMode)
	secure := strings.HasPrefix(global.GVA_CONFIG.Identity.RedirectURL, "https://")
	c.SetCookie(name, value, age, "/", "", secure, true)
	c.Header("Cache-Control", "no-store")
}
func identitySameOrigin(c *gin.Context) bool {
	expected, err := url.Parse(global.GVA_CONFIG.Identity.FrontendURL)
	if err != nil {
		return false
	}
	origin := c.GetHeader("Origin")
	if origin == "" {
		return false
	}
	parsed, err := url.Parse(origin)
	return err == nil && parsed.Scheme == expected.Scheme && parsed.Host == expected.Host && parsed.Path == "" && parsed.RawQuery == "" && parsed.Fragment == "" && parsed.User == nil
}

// IdentityOptions exposes only non-sensitive login capabilities.
// @Tags Identity
// @Summary 获取登录方式
// @Produce json
// @Success 200 {object} response.Response{data=result.IdentityOptions}
// @Router /admin/auth/options [get]
func (*IdentityApi) IdentityOptions(c *gin.Context) {
	cfg := global.GVA_CONFIG.Identity
	response.OkWithData(result.IdentityOptions{Enabled: cfg.Enabled, AccountURL: cfg.Issuer + "/account", LoginURL: global.GVA_CONFIG.System.RouterPrefix + "/admin/auth/login"}, c)
}

// IdentityLogin starts a browser-bound authorization-code transaction.
// @Tags Identity
// @Summary 跳转 Keycloak 登录
// @Param reauth query string false "空闲退出后传 1，重新验证本人身份"
// @Success 302 {string} string "重定向到 Keycloak；设置浏览器事务 Cookie"
// @Failure 503 {object} response.Response
// @Router /admin/auth/login [get]
func (*IdentityApi) IdentityLogin(c *gin.Context) {
	// A LAN/loopback entry must switch origins before issuing the browser-bound
	// state cookie, since OAuth returns to the configured HTTPS callback origin.
	cfg := global.GVA_CONFIG.Identity
	callback, parseErr := url.Parse(cfg.RedirectURL)
	if cfg.Enabled && parseErr == nil && callback.User == nil && callback.Host != "" && callback.Host != c.Request.Host && callback.RawQuery == "" && callback.Fragment == "" && strings.HasSuffix(callback.Path, "/callback") && (callback.Scheme == "https" || callback.Scheme == "http" && cfg.AllowsHTTPHost(callback.Hostname())) {
		callback.Path = strings.TrimSuffix(callback.Path, "/callback") + "/login"
		if c.Query("reauth") == "1" {
			callback.RawQuery = "reauth=1"
		}
		c.Header("Cache-Control", "no-store")
		c.Redirect(http.StatusFound, callback.String())
		return
	}
	r, err := identityService.Runtime()
	if err != nil {
		identityNavigationFailure(c, err)
		return
	}
	reauth, _ := c.Cookie(identityReauthCookie)
	target, state, browser, err := r.BeginLogin(c.Request.Context(), reauth == "1" || c.Query("reauth") == "1")
	if err != nil {
		identityNavigationFailure(c, err)
		return
	}
	identityCookie(c, identityBrowserCookieName(state), browser, 300)
	c.Redirect(http.StatusFound, target)
}

// IdentityCallback consumes state and code; no platform token is put in a redirect URL.
// @Tags Identity
// @Summary Keycloak 登录回调，首次认证自动创建平台用户映射
// @Param state query string true "登录事务 state"
// @Param code query string true "授权码"
// @Success 302 {string} string "设置刷新 Cookie 并返回配置的前端页面"
// @Failure 401 {object} response.Response
// @Failure 403 {object} response.Response "未开通平台访问"
// @Failure 503 {object} response.Response
// @Router /admin/auth/callback [get]
func (*IdentityApi) IdentityCallback(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	state, code := c.Query("state"), c.Query("code")
	name := identityBrowserCookieName(state)
	if name == "" || code == "" || c.Query("error") != "" || c.Query("iss") != "" && c.Query("iss") != global.GVA_CONFIG.Identity.Issuer {
		identityNavigationFailure(c, services.ErrIdentityDenied)
		return
	}
	r, err := identityService.Runtime()
	if err != nil {
		identityNavigationFailure(c, err)
		return
	}
	browser, _ := c.Cookie(name)
	identityCookie(c, name, "", -1)
	login, err := r.CompleteLogin(c.Request.Context(), state, browser, code)
	if err != nil {
		identityNavigationFailure(c, err)
		return
	}
	identityCookie(c, identityRefreshCookie, login.RefreshToken, int((8 * time.Hour).Seconds()))
	identityCookie(c, identityReauthCookie, "", -1)
	c.Redirect(http.StatusFound, global.GVA_CONFIG.Identity.FrontendURL)
}

// IdentityRefresh authenticates with the HttpOnly refresh cookie and exact Origin.
// @Tags Identity
// @Summary 后台刷新登录态
// @Param Origin header string true "配置的前端 Origin"
// @Param X-Session-ID header string false "已登录标签页所属会话"
// @Param X-Activity-Age-Ms header int false "最近一次用户操作距今的毫秒数，仅上报操作时携带，须同时提供会话 ID"
// @Success 200 {object} response.Response{data=result.IdentityLogin}
// @Failure 400 {object} response.Response
// @Failure 401 {object} response.Response
// @Failure 409 {object} response.Response
// @Failure 503 {object} response.Response
// @Router /admin/auth/refresh [post]
func (*IdentityApi) IdentityRefresh(c *gin.Context) {
	if !identitySameOrigin(c) {
		identityFailure(c, services.ErrIdentityDenied)
		return
	}
	r, err := identityService.Runtime()
	if err != nil {
		identityFailure(c, err)
		return
	}
	sid := c.GetHeader("X-Session-ID")
	var activityAge *time.Duration
	if value := c.GetHeader("X-Activity-Age-Ms"); value != "" {
		ms, err := strconv.ParseInt(value, 10, 64)
		if err != nil || sid == "" || ms < 0 || ms >= services.ConsoleIdleTimeout.Milliseconds() {
			c.JSON(http.StatusBadRequest, response.Response{Code: response.ERROR, Msg: "操作时间或会话标识无效"})
			return
		}
		age := time.Duration(ms) * time.Millisecond
		activityAge = &age
	}
	cookie, _ := c.Cookie(identityRefreshCookie)
	login, err := r.RefreshSession(c.Request.Context(), cookie, "admin", sid, activityAge)
	if err != nil {
		if errors.Is(err, services.ErrIdentityDenied) {
			if cookie != "" {
				// Background requests may have kept the shared SSO session alive.
				identityCookie(c, identityReauthCookie, "1", 8*60*60)
			}
			identityCookie(c, identityRefreshCookie, "", -1)
		}
		identityFailure(c, err)
		return
	}
	identityCookie(c, identityRefreshCookie, login.RefreshToken, int((8 * time.Hour).Seconds()))
	login.RefreshToken = ""
	response.OkWithData(login, c)
}

// IdentityMe returns the user authenticated by the administrative middleware.
// @Tags Identity
// @Summary 当前后台用户
// @Security ApiKeyAuth
// @Success 200 {object} response.Response
// @Failure 401 {object} response.Response
// @Router /admin/auth/me [get]
func (*IdentityApi) IdentityMe(c *gin.Context) {
	user, _ := c.Get("identityUser")
	response.OkWithData(gin.H{"user": user}, c)
}

// IdentityLogout revokes the local session before returning the standard SSO logout URL.
// @Tags Identity
// @Summary 退出后台并发起统一退出
// @Security ApiKeyAuth
// @Success 200 {object} response.Response "data.logoutUrl 为 Keycloak 退出地址"
// @Failure 401 {object} response.Response
// @Failure 503 {object} response.Response
// @Router /admin/auth/logout [post]
func (*IdentityApi) IdentityLogout(c *gin.Context) {
	r, err := identityService.Runtime()
	if err != nil {
		identityFailure(c, err)
		return
	}
	claims := utils.GetUserInfo(c)
	if claims == nil {
		identityFailure(c, services.ErrIdentityDenied)
		return
	}
	target, err := r.Logout(c.Request.Context(), claims.SessionID, true)
	identityCookie(c, identityRefreshCookie, "", -1)
	utils.ClearToken(c)
	if err != nil {
		identityFailure(c, err)
		return
	}
	response.OkWithData(gin.H{"logoutUrl": target}, c)
}

// IdentitySwitchAccount redirects to the provider's explicit browser logout confirmation.
// @Tags Identity
// @Summary 退出当前统一登录会话后切换账号
// @Success 302 {string} string "请求 Keycloak 确认退出，完成后返回固定登录入口"
// @Failure 503 {object} response.Response
// @Router /admin/auth/switch-account [get]
func (*IdentityApi) IdentitySwitchAccount(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	r, err := identityService.Runtime()
	if err != nil {
		identityFailure(c, err)
		return
	}
	target, err := r.SwitchAccountURL(c.Request.Context())
	if err != nil {
		identityFailure(c, err)
		return
	}
	c.Redirect(http.StatusFound, target)
}

// IdentityBackchannel accepts only a signed OIDC logout token, not a platform login token.
// @Tags Identity
// @Summary Keycloak 后端退出通知
// @Accept x-www-form-urlencoded
// @Param logout_token formData string true "签名的 OIDC Logout Token"
// @Success 200 {object} response.Response
// @Failure 401 {object} response.Response
// @Failure 503 {object} response.Response
// @Router /admin/auth/backchannel-logout [post]
func (*IdentityApi) IdentityBackchannel(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	r, err := identityService.Runtime()
	if err != nil {
		identityFailure(c, err)
		return
	}
	if err = r.BackchannelLogout(c.Request.Context(), c.PostForm("logout_token")); err != nil {
		identityFailure(c, err)
		return
	}
	response.Ok(c)
}

// BindIdentity requires the binding action and target role scope as well as router authorization.
// @Tags Identity
// @Summary 将已有后台用户显式绑定到 Keycloak 身份
// @Security ApiKeyAuth
// @Accept json
// @Param data body request.IdentityBinding true "后台用户与 Keycloak subject"
// @Success 200 {object} response.Response
// @Failure 401 {object} response.Response
// @Router /user/bindIdentity [post]
func (*IdentityApi) BindIdentity(c *gin.Context) {
	var input request.IdentityBinding
	if c.ShouldBindJSON(&input) != nil {
		response.FailWithMessage("绑定参数无效", c)
		return
	}
	if !requireUserAction(c, "bindIdentity", input.UserID) {
		return
	}
	r, err := identityService.Runtime()
	if err != nil {
		identityFailure(c, err)
		return
	}
	if err = r.BindAdmin(c.Request.Context(), input.UserID, strings.TrimSpace(input.Subject)); err != nil {
		identityFailure(c, err)
		return
	}
	response.Ok(c)
}
