package sitewechat

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"html/template"
	"net/http"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/flipped-aurora/gin-vue-admin/server/service"
	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
)

const bindCookie = "__Host-v17_wechat_bind"

var bindPage = template.Must(template.New("bind").Parse(`<!doctype html>
<html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>微信账号绑定</title>
<style>body{font:16px/1.65 system-ui,sans-serif;max-width:44rem;margin:3rem auto;padding:0 1rem;color:#213239}button{padding:.65rem 1.1rem}code{display:block;padding:1rem;background:#edf5f3;overflow-wrap:anywhere;font-size:1.05rem}</style>
<main><h1>微信账号绑定</h1>
{{if .Code}}<p>请在对应微信应用中粘贴绑定码并确认。绑定码在五分钟后失效。</p><code>{{.Code}}</code>
{{else}}<p>将已认证的业务账号绑定到{{.Channel}}。请在自己的微信应用中完成确认。</p>
<form method="post" action="/api/site-wechat/bind/confirm">
<input type="hidden" name="confirmation" value="{{.Confirmation}}"><button type="submit">生成绑定码</button>
</form>{{end}}</main></html>`))

type bindView struct {
	Channel, Confirmation, Code string
}

func showBindPage(c *gin.Context, data bindView) {
	var page bytes.Buffer
	if err := bindPage.Execute(&page, data); err != nil {
		c.String(http.StatusInternalServerError, "绑定页面暂不可用")
		return
	}
	c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	c.Data(http.StatusOK, "text/html; charset=utf-8", page.Bytes())
}

func (e endpoint) startBinding(c *gin.Context) {
	channel, appID := c.Query("channel"), c.Query("appId")
	if channel == "" || channel == sitecontrol.Mobile {
		channel = sitecontrol.Mobile
		if appID != "" && appID != e.config.MiniAppID {
			c.String(http.StatusBadRequest, "未知绑定渠道")
			return
		}
		appID = e.config.MiniAppID
	} else if channel != sitecontrol.Notify || !e.official[appID] {
		c.String(http.StatusBadRequest, "未知绑定渠道")
		return
	}
	state, stateErr := secret()
	browser, browserErr := secret()
	nonce, nonceErr := secret()
	if stateErr != nil || browserErr != nil || nonceErr != nil {
		c.String(http.StatusServiceUnavailable, "绑定服务暂不可用")
		return
	}
	now := time.Now().UTC()
	db := e.registry.DB.WithContext(c.Request.Context())
	if err := db.Where("expires_at <= ?", now).Delete(&browserFlow{}).Error; err != nil {
		c.String(http.StatusServiceUnavailable, "绑定服务暂不可用")
		return
	}
	flow := browserFlow{Digest: digest(state), Browser: digest(browser), Nonce: nonce,
		Verifier: oauth2.GenerateVerifier(), Channel: channel, AppID: appID, ExpiresAt: now.Add(5 * time.Minute)}
	if err := db.Create(&flow).Error; err != nil {
		c.String(http.StatusServiceUnavailable, "绑定服务暂不可用")
		return
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: bindCookie, Value: browser, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: 600})
	options := []oauth2.AuthCodeOption{oidc.Nonce(flow.Nonce), oauth2.S256ChallengeOption(flow.Verifier)}
	if acr := e.config.RequiredACR; acr != "" {
		claims, _ := json.Marshal(map[string]any{"id_token": map[string]any{"acr": map[string]any{"essential": true, "values": []string{acr}}}})
		options = append(options, oauth2.SetAuthURLParam("claims", string(claims)))
	}
	c.Redirect(http.StatusFound, e.oauth.AuthCodeURL(state, options...))
}

func (e endpoint) takeFlow(c *gin.Context, key string, confirmed bool) (browserFlow, error) {
	var flow browserFlow
	browser, err := c.Cookie(bindCookie)
	if err != nil || len(browser) != 43 || len(key) != 43 {
		return flow, ErrBinding
	}
	db := e.registry.DB.WithContext(c.Request.Context())
	now := time.Now().UTC()
	if err := db.First(&flow, "digest = ? AND browser = ? AND expires_at > ?", digest(key), digest(browser), now).Error; err != nil ||
		(flow.PersonID != "") != confirmed {
		return flow, ErrBinding
	}
	res := db.Where("digest = ? AND browser = ? AND expires_at > ?", flow.Digest, flow.Browser, now).Delete(&browserFlow{})
	if res.Error != nil || res.RowsAffected != 1 {
		return flow, ErrBinding
	}
	return flow, nil
}

func (e endpoint) bindingCallback(c *gin.Context) {
	flow, err := e.takeFlow(c, c.Query("state"), false)
	code := c.Query("code")
	if err != nil || code == "" || len(code) > 4096 {
		c.String(http.StatusForbidden, "登录校验已失效，请重新开始")
		return
	}
	ctx := oidc.ClientContext(c.Request.Context(), e.http)
	token, err := e.oauth.Exchange(ctx, code, oauth2.VerifierOption(flow.Verifier))
	if err != nil {
		c.String(http.StatusForbidden, "身份验证失败")
		return
	}
	raw, _ := token.Extra("id_token").(string)
	identity, err := e.provider.Verifier(&oidc.Config{ClientID: e.config.ClientID}).Verify(ctx, raw)
	if err != nil || subtle.ConstantTimeCompare([]byte(identity.Nonce), []byte(flow.Nonce)) != 1 {
		c.String(http.StatusForbidden, "身份验证失败")
		return
	}
	var claims struct {
		ACR string `json:"acr"`
		AZP string `json:"azp"`
	}
	if identity.Claims(&claims) != nil || e.config.RequiredACR != "" && claims.ACR != e.config.RequiredACR ||
		claims.AZP != "" && claims.AZP != e.config.ClientID || len(identity.Audience) > 1 && claims.AZP == "" {
		c.String(http.StatusForbidden, "身份验证失败")
		return
	}
	runtime, err := service.ServiceGroupApp.SystemServiceGroup.IdentityService.Runtime()
	if err != nil || runtime.VerifySubject(ctx, identity.Issuer, identity.Subject) != nil {
		c.String(http.StatusForbidden, "账号暂不可用于绑定")
		return
	}
	var person sitecontrol.Person
	db := e.registry.DB.WithContext(c.Request.Context())
	if err := db.First(&person, "issuer = ? AND subject = ? AND active = ?", identity.Issuer, identity.Subject, true).Error; err != nil {
		c.String(http.StatusForbidden, "账号暂不可用于绑定")
		return
	}
	confirm, err := secret()
	if err != nil || db.Create(&browserFlow{Digest: digest(confirm), Browser: flow.Browser, PersonID: person.ID,
		Channel: flow.Channel, AppID: flow.AppID, ExpiresAt: time.Now().UTC().Add(5 * time.Minute)}).Error != nil {
		c.String(http.StatusServiceUnavailable, "暂时无法生成绑定确认")
		return
	}
	label := "小程序"
	if flow.Channel == sitecontrol.Notify {
		label = "公众号"
	}
	showBindPage(c, bindView{Channel: label, Confirmation: confirm})
}

func (e endpoint) confirmBinding(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
	if c.GetHeader("Origin") != e.config.Origin {
		c.String(http.StatusForbidden, "绑定来源无效")
		return
	}
	flow, err := e.takeFlow(c, c.PostForm("confirmation"), true)
	if err != nil {
		c.String(http.StatusForbidden, "绑定确认已失效，请重新开始")
		return
	}
	code, err := e.registry.CreateCode(c.Request.Context(), flow.PersonID, flow.Channel, flow.AppID)
	if err != nil {
		c.String(http.StatusForbidden, "账号暂不可用于绑定")
		return
	}
	http.SetCookie(c.Writer, &http.Cookie{Name: bindCookie, Value: "", Path: "/", HttpOnly: true, Secure: true, MaxAge: -1})
	showBindPage(c, bindView{Code: code})
}
