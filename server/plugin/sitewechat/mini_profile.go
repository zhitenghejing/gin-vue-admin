package sitewechat

import (
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/gin-gonic/gin"
)

// miniProfile godoc
// @Tags SiteWechat
// @Summary 获取当前小程序登录账号和名称
// @Param Authorization header string true "Bearer 小程序会话"
// @Success 200 {object} response.Response
// @Router /site-wechat/mini/profile [get]
func (e endpoint) miniProfile(c *gin.Context) {
	session, _, ok := e.readMini(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var username, displayName string
	var err error
	if session.Issuer == e.localIssuer() {
		user, userErr := e.localUser(e.registry.DB.WithContext(ctx), session.Subject)
		username, displayName, err = user.Username, user.NickName, userErr
	} else {
		runtime, runtimeErr := (&system.IdentityService{}).Runtime()
		err = runtimeErr
		if err == nil {
			username, displayName, err = runtime.MobileProfile(ctx, session.Issuer, session.Subject)
		}
	}
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "账号资料暂不可用")
		return
	}
	if strings.TrimSpace(displayName) == "" {
		displayName = username
	}
	miniOK(c, gin.H{"username": username, "displayName": displayName})
}
