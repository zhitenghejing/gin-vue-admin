package sitewechat

import (
	"context"
	"errors"
	"net/http"
	"strings"

	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func (e endpoint) localIssuer() string {
	return e.config.Origin + "/api/site-wechat/local"
}

func (e endpoint) localUser(db *gorm.DB, subject string) (model.SysUser, error) {
	if subject != e.config.LocalUserID.String() {
		return model.SysUser{}, system.ErrIdentityDenied
	}
	return system.UserServiceApp.EnabledLocalUser(db, e.config.LocalUserID)
}

func (e endpoint) miniIdentity(ctx context.Context, issuer, subject string) (username, credentialTag string, err error) {
	if issuer == e.localIssuer() {
		user, err := e.localUser(e.registry.DB.WithContext(ctx), subject)
		return user.Username, digest(user.Password), err
	}
	if issuer != e.config.Issuer {
		return "", "", system.ErrIdentityDenied
	}
	username, err = e.identity(ctx, issuer, subject)
	return username, "", err
}

type miniAuthOptions struct {
	LocalPassword bool `json:"localPassword"`
	SSO           bool `json:"sso"`
}

// miniAuthOptions godoc
// @Tags SiteWechat
// @Summary 获取小程序账号登录方式
// @Success 200 {object} response.Response{data=miniAuthOptions}
// @Router /site-wechat/mini/auth-options [get]
func (e endpoint) miniAuthOptions(c *gin.Context) {
	miniOK(c, miniAuthOptions{LocalPassword: e.config.LocalUserID != uuid.Nil, SSO: e.config.EnableSSO})
}

type miniPasswordInput struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// miniPasswordLogin godoc
// @Tags SiteWechat
// @Summary 使用获准的 GVA 本地用户账号登录
// @Param data body miniPasswordInput true "GVA 用户名和本地密码"
// @Success 200 {object} response.Response{data=miniLoginResult}
// @Failure 400 {object} response.Response
// @Failure 401 {object} response.Response
// @Failure 429 {object} response.Response
// @Failure 503 {object} response.Response
// @Router /site-wechat/mini/password/login [post]
func (e endpoint) miniPasswordLogin(c *gin.Context) {
	if e.config.LocalUserID == uuid.Nil {
		miniError(c, http.StatusServiceUnavailable, "GVA 本地账号登录未启用")
		return
	}
	var input miniPasswordInput
	if miniBody(c, &input) != nil || input.Username == "" || len(input.Username) > 64 ||
		input.Password == "" || len(input.Password) > 72 {
		miniError(c, http.StatusBadRequest, "请输入有效账号和密码")
		return
	}
	if !e.localAttempts.Allow() {
		c.Header("Retry-After", "6")
		miniError(c, http.StatusTooManyRequests, "登录过于频繁，请稍后重试")
		return
	}
	db := e.registry.DB.WithContext(c.Request.Context())
	user, err := system.UserServiceApp.AuthenticateLocalUser(db, e.config.LocalUserID, strings.TrimSpace(input.Username), input.Password)
	if errors.Is(err, system.ErrIdentityDenied) {
		miniError(c, http.StatusUnauthorized, "账号或密码错误")
		return
	}
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "GVA 账号暂不可用")
		return
	}
	issuer, subject := e.localIssuer(), user.UUID.String()
	var link miniIdentityBinding
	err = db.First(&link, "app_id = ? AND issuer = ? AND subject = ?", e.config.MiniAppID, issuer, subject).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		miniError(c, http.StatusServiceUnavailable, "微信绑定状态暂不可用")
		return
	}
	session, err := e.createMiniSession(db, issuer, subject, "", digest(user.Password), true)
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "小程序会话暂不可用")
		return
	}
	session.Bound, session.WechatBound, session.Username = true, link.OpenID != "", user.Username
	miniOK(c, session)
}
