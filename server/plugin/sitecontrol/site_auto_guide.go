package sitecontrol

import (
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/gin-gonic/gin"
)

// Only this static, customer-neutral document is shareable. Never render
// database rows or deployment settings into the download.
//
//go:embed onboarding-guide.html
var guideHTML []byte

const guideTTL = 7 * 24 * time.Hour

func guideSignature(expires string) string {
	key, err := base64.StdEncoding.DecodeString(global.GVA_CONFIG.Identity.WithEnvironment().EncryptionKey)
	if err != nil || len(key) != 32 {
		return ""
	}
	// Use a distinct document key. A new release with changed instructions
	// invalidates the old URL rather than serving different bytes.
	derive := hmac.New(sha256.New, key)
	derive.Write([]byte("gva/site-control/onboarding-guide/v1"))
	mac := hmac.New(sha256.New, derive.Sum(nil))
	mac.Write([]byte(expires + "\n"))
	mac.Write(guideHTML)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func guideURL(path string, until time.Time) string {
	expiry := strconv.FormatInt(until.Unix(), 10)
	sig := guideSignature(expiry)
	if sig == "" {
		return ""
	}
	return path + "?expires=" + expiry + "&signature=" + sig
}

func onboardingGuideURL() string {
	prefix := "/api" + global.GVA_CONFIG.System.RouterPrefix
	if redirect, err := url.Parse(global.GVA_CONFIG.Identity.RedirectURL); err == nil && strings.HasSuffix(redirect.Path, "/admin/auth/callback") {
		prefix = strings.TrimSuffix(redirect.Path, "/admin/auth/callback")
	}
	return guideURL(prefix+"/site-control/onboarding-guide", time.Now().Add(guideTTL))
}

// guide godoc
// @Tags SiteControl
// @Summary 通过管理员生成的限时链接下载通用站点接入说明
// @Produce application/octet-stream
// @Param expires query integer true "到期时间，Unix 秒"
// @Param signature query string true "绑定说明文件内容和有效期的签名"
// @Success 200 {file} file "站点接入说明 HTML"
// @Failure 404 "链接无效或已过期"
// @Router /site-control/onboarding-guide [get]
func (a API) guide(c *gin.Context) {
	c.Header("Cache-Control", "no-store, no-transform")
	expiry := c.Query("expires")
	until, err := strconv.ParseInt(expiry, 10, 64)
	now := time.Now()
	if a.service.automation == nil || err != nil || until <= now.Unix() || until > now.Add(guideTTL).Unix() {
		c.Status(http.StatusNotFound)
		return
	}
	expected := guideSignature(expiry)
	if expected == "" || !hmac.Equal([]byte(c.Query("signature")), []byte(expected)) {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="site-onboarding.html"`)
	c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Referrer-Policy", "no-referrer")
	// HTML optimizers on public gateways would otherwise change the attachment.
	c.Data(http.StatusOK, "application/octet-stream", guideHTML)
}
