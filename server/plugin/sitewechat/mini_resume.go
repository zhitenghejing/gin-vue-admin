package sitewechat

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const resumeCookie = "__Host-v17_mini_resume"

type miniResumeInput struct {
	Ticket string `json:"ticket"`
	Proof  string `json:"proof"`
}

func (e endpoint) miniSSOResume(c *gin.Context) {
	var input miniResumeInput
	if !e.config.EnableSSO || miniBody(c, &input) != nil || len(input.Ticket) != 43 || (input.Proof != "" && len(input.Proof) != 43) {
		miniError(c, http.StatusBadRequest, "小程序登录请求无效")
		return
	}
	db := e.registry.DB.WithContext(c.Request.Context())
	var row miniLoginChallenge
	err := db.Where("ticket_digest = ? AND app_id = ? AND expires_at > ?", digest(input.Ticket), e.config.MiniAppID, time.Now().UTC()).Take(&row).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		miniError(c, http.StatusServiceUnavailable, "登录状态暂不可用")
		return
	}
	if err != nil || (input.Proof != "" && digest(input.Proof) != row.ResumeDigest) {
		miniError(c, http.StatusForbidden, "登录请求已失效，请重新登录")
		return
	}
	if row.CodeDigest == "" || input.Proof != "" {
		miniOK(c, gin.H{"confirmed": row.Confirmed && input.Proof != ""})
		return
	}
	proof, err := secret()
	if err != nil {
		miniError(c, http.StatusServiceUnavailable, "登录状态暂不可用")
		return
	}
	result := db.Model(&miniLoginChallenge{}).
		Where("digest = ? AND confirmed = ? AND resume_digest = ?", row.Digest, false, row.ResumeDigest).
		Update("resume_digest", digest(proof))
	if result.Error != nil || result.RowsAffected != 1 {
		miniError(c, http.StatusConflict, "登录状态已变化，请重试")
		return
	}
	miniOK(c, gin.H{"proof": proof, "confirmed": false})
}

func showMiniResume(c *gin.Context) {
	nonce, err := secret()
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	c.Header("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(`<!doctype html><html lang="zh-CN">
<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>账号登录</title><p id="status">正在返回小程序…</p><button id="retry" hidden>重试</button>
<script nonce="`+nonce+`">
const proof = /^#proof=([A-Za-z0-9_-]{43})$/.exec(location.hash);
const retry = document.getElementById('retry');
const statusText = document.getElementById('status');
retry.onclick = confirmLogin;
async function confirmLogin() {
	if (!proof) {
		statusText.textContent = '登录请求已失效，请返回小程序重新登录。';
		return;
	}
	retry.hidden = true;
	statusText.textContent = '正在返回小程序…';
	try {
		const response = await fetch(location.pathname, {
			method: 'POST', credentials: 'same-origin',
			headers: {'Content-Type': 'application/json'},
			body: JSON.stringify({proof: proof[1]})
		});
		if (response.ok) return;
	} catch (error) {}
	statusText.textContent = '暂时无法确认登录，请重试或返回小程序重新登录。';
	retry.hidden = false;
}
confirmLogin();
</script></html>`))
}

func (e endpoint) confirmMiniResume(c *gin.Context) {
	var input struct {
		Proof string `json:"proof"`
	}
	receipt, err := c.Cookie(resumeCookie)
	origin, parseErr := url.Parse(e.bindingURL)
	if !e.config.EnableSSO || err != nil || len(receipt) != 43 || parseErr != nil ||
		c.GetHeader("Origin") != origin.Scheme+"://"+origin.Host || c.ContentType() != "application/json" ||
		miniBody(c, &input) != nil || len(input.Proof) != 43 {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	result := e.registry.DB.WithContext(c.Request.Context()).Model(&miniLoginChallenge{}).
		Where("app_id = ? AND code_digest = ? AND resume_digest = ? AND expires_at > ?",
			e.config.MiniAppID, digest(receipt), digest(input.Proof), time.Now().UTC()).
		Update("confirmed", true)
	if result.Error != nil || result.RowsAffected != 1 {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: resumeCookie, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	c.Status(http.StatusNoContent)
}
