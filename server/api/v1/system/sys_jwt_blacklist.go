package system

import (
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/utils"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type JwtApi struct{}

// JsonInBlacklist
// @Tags      Jwt
// @Summary   jwt加入黑名单
// @Security  ApiKeyAuth
// @accept    application/json
// @Produce   application/json
// @Success   200  {object}  response.Response{msg=string}  "jwt加入黑名单"
// @Router    /jwt/jsonInBlacklist [post]
func (j *JwtApi) JsonInBlacklist(c *gin.Context) {
	if global.GVA_CONFIG.Identity.Enabled {
		runtime, err := identityService.Runtime()
		if err != nil {
			identityFailure(c, err)
			return
		}
		claims := utils.GetUserInfo(c)
		if claims == nil {
			response.NoAuth("登录状态无效", c)
			return
		}
		if err = runtime.Revoke(c.Request.Context(), claims.SessionID); err != nil {
			identityFailure(c, err)
			return
		}
		identityCookie(c, identityRefreshCookie, "", -1)
		utils.ClearToken(c)
		response.Ok(c)
		return
	}

	token := utils.GetToken(c)
	jwt := system.JwtBlacklist{Jwt: token}
	err := jwtService.JsonInBlacklist(jwt)
	if err != nil {
		global.GVA_LOG.Error("jwt作废失败!", zap.Error(err))
		response.FailWithMessage("jwt作废失败", c)
		return
	}
	utils.ClearToken(c)
	response.OkWithMessage("jwt作废成功", c)
}
