package system

import (
	"github.com/flipped-aurora/gin-vue-admin/server/middleware"
	"github.com/gin-gonic/gin"
)

type IdentityRouter struct{}

func (*IdentityRouter) InitIdentityRouter(public *gin.RouterGroup) {
	auth := public.Group("admin/auth")
	auth.Use(middleware.IdentityRequestSize())
	auth.GET("options", identityApi.IdentityOptions)
	auth.GET("login", identityApi.IdentityLogin)
	auth.GET("switch-account", identityApi.IdentitySwitchAccount)
	auth.GET("callback", identityApi.IdentityCallback)
	auth.POST("refresh", identityApi.IdentityRefresh)
	auth.POST("backchannel-logout", identityApi.IdentityBackchannel)
	authenticated := auth.Group("").Use(middleware.JWTAuth())
	authenticated.GET("me", identityApi.IdentityMe)
	authenticated.POST("logout", identityApi.IdentityLogout)
}
