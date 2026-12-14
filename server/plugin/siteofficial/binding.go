package siteofficial

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm/clause"
)

const stateCookie = "__Host-gva-official-state"
const sessionCookie = "__Host-gva-official"

type BrowserState struct {
	Digest        string    `gorm:"size:64;primaryKey"`
	BrowserDigest string    `gorm:"size:64;not null"`
	AppID         string    `gorm:"size:64;not null"`
	ExpiresAt     time.Time `gorm:"index"`
}

func (BrowserState) TableName() string { return "site_official_oauth_states" }

type BrowserSession struct {
	Digest    string    `gorm:"size:64;primaryKey"`
	AppID     string    `gorm:"size:64;not null"`
	OpenID    string    `gorm:"size:128;not null"`
	ExpiresAt time.Time `gorm:"index"`
}

func (BrowserSession) TableName() string { return "site_official_browser_sessions" }

func browserSecret() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func digest(value string) string {
	s := sha256.Sum256([]byte(value))
	return hex.EncodeToString(s[:])
}

func header(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'; style-src 'unsafe-inline'")
}

func cookie(c *gin.Context, name, value string, age int) {
	http.SetCookie(c.Writer, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: age,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func (a api) bindingFailure(c *gin.Context, status int, message string) {
	header(c)
	c.String(status, "%s", message)
}

func canonicalHost(app App, c *gin.Context) bool {
	u, err := url.Parse(app.Origin)
	return err == nil && strings.EqualFold(u.Host, c.Request.Host)
}

func (a api) start(c *gin.Context) {
	header(c)
	app, ok := a.apps[c.Query("appId")]
	if !ok || !canonicalHost(app, c) {
		a.bindingFailure(c, http.StatusNotFound, "未配置此公众号")
		return
	}
	state, err := browserSecret()
	if err != nil {
		a.bindingFailure(c, http.StatusServiceUnavailable, "暂时无法开始绑定，请稍后重试")
		return
	}
	proof, err := browserSecret()
	if err != nil {
		a.bindingFailure(c, http.StatusServiceUnavailable, "暂时无法开始绑定，请稍后重试")
		return
	}
	now := time.Now().UTC()
	db := a.db.WithContext(c.Request.Context())
	_ = db.Where("expires_at < ?", now).Delete(&BrowserState{}).Error
	_ = db.Where("expires_at < ?", now).Delete(&BrowserSession{}).Error
	row := BrowserState{Digest: digest(state), BrowserDigest: digest(proof), AppID: app.AppID, ExpiresAt: now.Add(5 * time.Minute)}
	if err := db.Create(&row).Error; err != nil {
		a.bindingFailure(c, http.StatusServiceUnavailable, "暂时无法开始绑定，请稍后重试")
		return
	}
	cookie(c, stateCookie, proof, 300)
	c.Redirect(http.StatusFound, app.oauthURL(state))
}

func (a api) callback(c *gin.Context) {
	header(c)
	state, code := c.Query("state"), c.Query("code")
	browser, _ := c.Cookie(stateCookie)
	if len(state) != 43 || len(browser) != 43 || code == "" || len(code) > 512 {
		a.bindingFailure(c, http.StatusForbidden, "公众号验证已失效，请重新开始")
		return
	}
	db := a.db.WithContext(c.Request.Context())
	var row BrowserState
	err := db.First(&row, "digest = ? AND expires_at > ?", digest(state), time.Now().UTC()).Error
	app, exists := a.apps[row.AppID]
	if err != nil || !exists || !canonicalHost(app, c) ||
		subtle.ConstantTimeCompare([]byte(row.BrowserDigest), []byte(digest(browser))) != 1 {
		a.bindingFailure(c, http.StatusForbidden, "公众号验证已失效，请重新开始")
		return
	}
	consume := db.Where("digest = ? AND browser_digest = ? AND expires_at > ?",
		row.Digest, row.BrowserDigest, time.Now().UTC()).Delete(&BrowserState{})
	if consume.Error != nil || consume.RowsAffected != 1 {
		a.bindingFailure(c, http.StatusForbidden, "公众号验证已失效，请重新开始")
		return
	}
	cookie(c, stateCookie, "", -1)
	openID, err := a.provider.openID(c.Request.Context(), app, code)
	if err != nil {
		a.bindingFailure(c, http.StatusServiceUnavailable, "公众号验证未通过，请重新开始")
		return
	}
	session, err := browserSecret()
	if err != nil {
		a.bindingFailure(c, http.StatusServiceUnavailable, "暂时无法保存验证，请重新开始")
		return
	}
	if err := db.Create(&BrowserSession{Digest: digest(session), AppID: app.AppID, OpenID: openID,
		ExpiresAt: time.Now().UTC().Add(10 * time.Minute)}).Error; err != nil {
		a.bindingFailure(c, http.StatusServiceUnavailable, "暂时无法保存验证，请重新开始")
		return
	}
	cookie(c, sessionCookie, session, 600)
	c.Redirect(http.StatusSeeOther, "/api/site-official/binding")
}

func (a api) session(c *gin.Context) (BrowserSession, App, string, error) {
	session, _ := c.Cookie(sessionCookie)
	if len(session) != 43 {
		return BrowserSession{}, App{}, "", errors.New("请先完成公众号验证")
	}
	var row BrowserSession
	err := a.db.WithContext(c.Request.Context()).First(&row, "digest = ? AND expires_at > ?", digest(session), time.Now().UTC()).Error
	app, exists := a.apps[row.AppID]
	if err != nil || !exists || !canonicalHost(app, c) {
		return BrowserSession{}, App{}, "", errors.New("请先完成公众号验证")
	}
	return row, app, digest(session + ":form"), nil
}

var bindingPage = template.Must(template.New("siteOfficial").Parse(`<!doctype html>
<html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>公众号告警接收</title>
<style>
  :root{color-scheme:light;accent-color:var(--accent);--canvas:#fcfcfd;--surface:#fff;--text:#0c1018;--border:#e5e7eb;--accent:#6c53b1;--on-accent:#fff}
  @media(prefers-color-scheme:dark){
    :root{color-scheme:dark;--canvas:#0c0c0e;--surface:#161618;--text:#f2f2f2;--border:#333337;--accent:#9470ff;--on-accent:#130c24}
  }
  body{margin:0;color:var(--text);background:var(--canvas);font:1rem/1.65 system-ui,sans-serif}
  main{max-width:34rem;margin:auto;padding:2rem 1.25rem}
  form{margin:1.2rem 0;padding:1.05rem;background:var(--surface);border:1px solid var(--border);border-radius:.5rem}
  input[type=text]{display:block;font:inherit;padding:.45rem;width:100%;box-sizing:border-box;margin:.4rem 0}
  button{font:inherit;padding:.55rem .85rem;background:var(--accent);color:var(--on-accent);border:0;border-radius:.5rem;margin-top:.5rem}
  :focus-visible{outline:2px solid var(--accent);outline-offset:2px}
</style>
<main><h1>公众号告警接收</h1><p>{{.Label}}</p>
<dl><dt>绑定状态</dt><dd>{{.Binding}}</dd><dt>接收状态</dt><dd>{{.Consent}}</dd></dl>
{{if .Bound}}<form method="post" action="/api/site-official/consent">
<input type="hidden" name="csrf" value="{{.CSRF}}">
{{if .Allowed}}<button name="action" value="pause">暂停接收</button>
{{else}}<button name="action" value="enable">开启接收</button>{{end}}
<button name="action" value="unbind">解除绑定</button>
</form>{{else}}<form method="post" action="/api/site-official/redeem" autocomplete="off">
<input type="hidden" name="csrf" value="{{.CSRF}}">
<label>中控或统一认证绑定页生成的绑定码<input type="text" name="code" maxlength="128" required></label>
<label><input type="checkbox" name="allow" value="yes">同意接收此公众号的已授权运维告警</label>
<button type="submit">确认绑定</button></form>{{end}}</main></html>`))

func (a api) binding(c *gin.Context) {
	header(c)
	session, app, csrf, err := a.session(c)
	if err != nil {
		a.bindingFailure(c, http.StatusUnauthorized, "请先完成公众号验证")
		return
	}
	ctx := c.Request.Context()
	personID, _ := a.registry.Lookup(ctx, "notify", app.AppID, session.OpenID)
	model := struct {
		Label, Binding, Consent, CSRF string
		Bound, Allowed                bool
	}{Label: app.Label, Binding: "未绑定", Consent: "未开启", CSRF: csrf}
	if personID != "" {
		model.Bound, model.Binding = true, "已绑定"
		var consent Consent
		err := a.db.WithContext(ctx).First(&consent, "app_id = ? AND open_id = ?", app.AppID, session.OpenID).Error
		if err == nil && consent.Allowed {
			model.Allowed = true
			follows, err := a.provider.following(ctx, app, session.OpenID)
			switch {
			case err != nil:
				model.Consent = "已授权，关注状态暂不可用"
			case follows:
				model.Consent = "已开启，实际投递按业务权限判定"
			default:
				model.Consent = "已授权，仍需关注公众号"
			}
		}
	}
	c.Header("Content-Type", "text/html; charset=utf-8")
	_ = bindingPage.Execute(c.Writer, model)
}

func (a api) confirmed(c *gin.Context) (BrowserSession, App, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	session, app, csrf, err := a.session(c)
	if err != nil || c.Request.ParseForm() != nil ||
		subtle.ConstantTimeCompare([]byte(csrf), []byte(c.Request.PostForm.Get("csrf"))) != 1 {
		a.bindingFailure(c, http.StatusForbidden, "验证失效，请重新开始")
		return BrowserSession{}, App{}, false
	}
	return session, app, true
}

func (a api) writeConsent(c *gin.Context, session BrowserSession, allowed bool) error {
	consent := Consent{AppID: session.AppID, OpenID: session.OpenID, Allowed: allowed, UpdatedAt: time.Now().UTC()}
	return a.db.WithContext(c.Request.Context()).Clauses(clause.OnConflict{UpdateAll: true}).Create(&consent).Error
}

func (a api) redeem(c *gin.Context) {
	header(c)
	session, app, valid := a.confirmed(c)
	if !valid {
		return
	}
	code := strings.TrimSpace(c.Request.PostForm.Get("code"))
	if code == "" || len(code) > 128 {
		a.bindingFailure(c, http.StatusBadRequest, "请输入有效绑定码")
		return
	}
	if _, err := a.registry.Redeem(c.Request.Context(), code, "notify", app.AppID, session.OpenID); err != nil {
		a.bindingFailure(c, http.StatusForbidden, "绑定码无效、已使用或无法绑定此身份")
		return
	}
	if err := a.writeConsent(c, session, c.Request.PostForm.Get("allow") == "yes"); err != nil {
		a.bindingFailure(c, http.StatusServiceUnavailable, "已绑定，接收偏好保存失败，请在绑定页重试")
		return
	}
	c.Redirect(http.StatusSeeOther, "/api/site-official/binding")
}

func (a api) consent(c *gin.Context) {
	header(c)
	session, app, valid := a.confirmed(c)
	if !valid {
		return
	}
	if _, err := a.registry.Lookup(c.Request.Context(), "notify", app.AppID, session.OpenID); err != nil {
		a.bindingFailure(c, http.StatusForbidden, "请先关联业务账号")
		return
	}
	var err error
	switch c.Request.PostForm.Get("action") {
	case "enable":
		err = a.writeConsent(c, session, true)
	case "pause":
		err = a.writeConsent(c, session, false)
	case "unbind":
		err = a.writeConsent(c, session, false)
		if err == nil {
			err = a.registry.Revoke(c.Request.Context(), "notify", app.AppID, session.OpenID)
		}
	default:
		a.bindingFailure(c, http.StatusBadRequest, "接收操作无效")
		return
	}
	if err != nil {
		a.bindingFailure(c, http.StatusServiceUnavailable, "接收偏好暂未更新，请稍后重试")
		return
	}
	c.Redirect(http.StatusSeeOther, "/api/site-official/binding")
}
