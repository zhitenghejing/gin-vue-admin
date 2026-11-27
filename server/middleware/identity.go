package middleware

import (
	"net/http"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service"
	"github.com/gin-gonic/gin"
)

// IdentityRequestSize bounds public auth bodies and applies shared admission limits.
func IdentityRequestSize() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
		if global.GVA_CONFIG.Identity.Enabled {
			limit := 0
			switch {
			case strings.HasSuffix(c.Request.URL.Path, "/login"):
				limit = 10
			case strings.HasSuffix(c.Request.URL.Path, "/refresh"):
				limit = 120
			}
			if limit > 0 {
				allowed, err := service.ServiceGroupApp.SystemServiceGroup.IdentityService.AllowAttempt(c.Request.Context(), c.ClientIP(), c.Request.URL.Path, limit)
				if err != nil {
					c.JSON(http.StatusServiceUnavailable, response.Response{Code: response.ERROR, Msg: "认证服务暂不可用"})
					c.Abort()
					return
				}
				if !allowed {
					c.Header("Retry-After", "60")
					c.JSON(http.StatusTooManyRequests, response.Response{Code: response.ERROR, Msg: "登录请求过于频繁"})
					c.Abort()
					return
				}
			}
		}
		c.Next()
	}
}
