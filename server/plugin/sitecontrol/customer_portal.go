package sitecontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"html/template"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
)

const siteCustomerCookie = "__Secure-gva_customer_site"
const siteCustomerFlowCookie = "__Secure-gva_customer_flow"
const customerAuthAge = 10 * time.Minute

type customerPortal struct {
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	// Existing portal files also define the gateway's step-up policy. Keep
	// those fields independent of the optional portal/WeChat password login.
	GatewayACR            string `json:"requiredACR"`
	GatewayFlow           string `json:"browserFlowId"`
	ConsolePasswordFlowID string `json:"consolePasswordFlowId"`
	loginACR              string
	issuer                string
	origin                string
	path                  string
	routePath             string
	http                  *http.Client
}

type customerLoginFlow struct {
	Digest    string    `gorm:"size:64;primaryKey"`
	Browser   string    `gorm:"size:64;not null"`
	Nonce     string    `gorm:"size:43;not null"`
	Verifier  string    `gorm:"size:128;not null"`
	ExpiresAt time.Time `gorm:"not null;index"`
}

type customerSiteSession struct {
	Digest    string    `gorm:"size:64;primaryKey"`
	PersonID  string    `gorm:"size:36;not null;index"`
	ExpiresAt time.Time `gorm:"not null;index"`
}

var customerPage = template.Must(template.New("customer-site").Parse(`<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>我的客户站点</title><style>
body{margin:2.5rem auto;padding:0 1.25rem;max-width:46rem;background:#f5f7fa;color:#17283b;font:16px/1.6 system-ui,sans-serif}main{background:#fff;border:1px solid #dfe6ec;border-radius:.8rem;padding:1.5rem}h1{font-size:1.6rem;margin-top:0}ul{list-style:none;padding:0}li{border-top:1px solid #dfe6ec;padding:1rem 0}form{display:inline}a,button{font:inherit;color:#155da4}button{background:white;border:1px solid #9ab6d4;border-radius:.4rem;padding:.3rem .8rem;cursor:pointer}</style>
<main><h1>我的客户站点</h1>{{if .Message}}<p role="status">{{.Message}}</p>{{end}}
{{if .Name}}<p>{{.Name}}</p><ul>{{range .Sites}}<li><strong>{{.SiteName}}</strong> · {{.TenantName}}<br>
{{if eq .State "ready"}}<form method="post" action="{{$.Path}}/launch"><input type="hidden" name="siteId" value="{{.SiteID}}"><button>进入夜莺</button></form>{{else}}{{index $.Labels .State}}{{end}}</li>{{else}}<li>暂无可访问的客户站点。</li>{{end}}</ul>
<form method="post" action="{{.Path}}/logout"><button>退出站点访问</button></form>{{else if .Back}}<a href="{{.Path}}">返回站点列表</a>{{else}}<a href="{{.Path}}/login">登录致慧</a>{{end}}</main></html>`))

func loadCustomerPortal(file, path string) (*customerPortal, error) {
	if file == "" {
		return nil, nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, ErrUnavailable
	}
	var portal customerPortal
	if json.Unmarshal(data, &portal) != nil || portal.ClientID == "" || portal.ClientSecret == "" || portal.GatewayACR == "" {
		return nil, ErrInvalid
	}
	cfg := global.GVA_CONFIG.Identity
	portal.loginACR = portal.GatewayACR
	if portal.ConsolePasswordFlowID != "" {
		if strings.TrimSpace(portal.ConsolePasswordFlowID) == "" || portal.ConsolePasswordFlowID == portal.GatewayFlow ||
			strings.TrimSpace(cfg.ConsoleMFAACR) == "" || cfg.ConsoleMFAACR == portal.GatewayACR {
			return nil, ErrInvalid
		}
		portal.loginACR = cfg.ConsoleMFAACR
	}
	redirect, err := canonicalHTTPS(cfg.RedirectURL)
	if err != nil || !strings.HasSuffix(redirect.Path, "/admin/auth/callback") || portal.ClientID == cfg.ClientID {
		return nil, ErrInvalid
	}
	portal.issuer, portal.origin = cfg.Issuer, configuredOrigin("GVA_SITE_CUSTOMER_ORIGIN", "https://"+redirect.Host)
	if portal.origin == "" {
		return nil, ErrInvalid
	}
	portal.path = strings.TrimSuffix(redirect.Path, "/admin/auth/callback") + "/site-control/customer"
	portal.routePath = path
	portal.http, err = system.IdentityHTTPClient(os.Getenv("GVA_IDENTITY_HTTP_PROXY"))
	if err != nil {
		return nil, err
	}
	return &portal, nil
}

func (p *customerPortal) provider(ctx context.Context) (*oidc.Provider, oauth2.Config, error) {
	provider, err := oidc.NewProvider(ctx, p.issuer)
	if err != nil {
		return nil, oauth2.Config{}, ErrUnavailable
	}
	return provider, oauth2.Config{ClientID: p.ClientID, ClientSecret: p.ClientSecret, Endpoint: provider.Endpoint(),
		RedirectURL: p.origin + p.path + "/callback", Scopes: []string{oidc.ScopeOpenID}}, nil
}

func (p *customerPortal) cookie(c *gin.Context, name, value string, age int) {
	http.SetCookie(c.Writer, &http.Cookie{Name: name, Value: value, Path: p.path, Secure: true,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: age})
}

func (p *customerPortal) render(c *gin.Context, message, name string, sites []MySite) {
	var page bytes.Buffer
	view := struct {
		Path, Message, Name string
		Sites               []MySite
		Back                bool
		Labels              map[string]string
	}{p.path, message, name, sites, c.Request.Method == http.MethodPost, map[string]string{"offline": "站点或 VPN 网关离线", "syncing": "等待夜莺应用授权", "scheduled": "授权尚未生效", "mapping-error": "夜莺账号关联失败，请联系站点管理员"}}
	if err := customerPage.Execute(&page, view); err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' https:; frame-ancestors 'none'; base-uri 'none'")
	c.Data(http.StatusOK, "text/html; charset=utf-8", page.Bytes())
}

func (a API) registerCustomerPortal(engine *gin.Engine) {
	portal := a.portal
	routes := engine.Group(portal.routePath, func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("X-Content-Type-Options", "nosniff")
	})
	routes.GET("", func(c *gin.Context) {
		// Chromium otherwise sends a null Origin for the portal's own form POSTs.
		c.Header("Referrer-Policy", "same-origin")
		actor, err := a.customerActor(c)
		if err != nil {
			message := ""
			if c.Query("error") == "login" {
				message = "登录未完成。请确认账号已启用并重新登录。"
			}
			portal.render(c, message, "", nil)
			return
		}
		person, err := personForActor(a.service.DB.WithContext(c.Request.Context()), actor)
		if err != nil {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		sites, err := a.service.ChannelSites(c.Request.Context(), person.ID, Web)
		if err != nil {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		portal.render(c, "", person.Name, sites)
	})
	routes.GET("/login", func(c *gin.Context) { a.beginCustomerLogin(c, portal) })
	routes.GET("/callback", func(c *gin.Context) { a.completeCustomerLogin(c, portal) })
	routes.POST("/launch", func(c *gin.Context) {
		if c.GetHeader("Origin") != portal.origin {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		actor, err := a.customerActor(c)
		if err != nil {
			c.Redirect(http.StatusSeeOther, portal.path+"?error=login")
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2048)
		result, err := a.service.StartLaunch(c.Request.Context(), actor, c.PostForm("siteId"))
		if err != nil {
			portal.render(c, "当前无法进入站点，请返回站点列表刷新授权状态。", "", nil)
			return
		}
		// The redirect is a fresh server-generated HTTPS URL for this grant's fixed site.
		c.Header("Location", result.URL)
		c.Status(http.StatusSeeOther)
	})
	routes.POST("/logout", func(c *gin.Context) {
		if c.GetHeader("Origin") != portal.origin {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		if cookie, err := c.Cookie(siteCustomerCookie); err == nil && len(cookie) == 43 {
			if err := a.service.DB.WithContext(c.Request.Context()).Delete(&customerSiteSession{}, "digest = ?", credentialDigest(cookie)).Error; err != nil {
				c.AbortWithStatus(http.StatusServiceUnavailable)
				return
			}
		}
		portal.cookie(c, siteCustomerCookie, "", -1)
		c.Redirect(http.StatusSeeOther, portal.path)
	})
}

func (a API) beginCustomerLogin(c *gin.Context, portal *customerPortal) {
	ctx := oidc.ClientContext(c.Request.Context(), portal.http)
	_, config, err := portal.provider(ctx)
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	state, stateErr := credentialSecret()
	browser, browserErr := credentialSecret()
	nonce, nonceErr := credentialSecret()
	if stateErr != nil || browserErr != nil || nonceErr != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	now := time.Now().UTC()
	db := a.service.DB.WithContext(ctx)
	flow := customerLoginFlow{Digest: credentialDigest(state), Browser: credentialDigest(browser), Nonce: nonce,
		Verifier: oauth2.GenerateVerifier(), ExpiresAt: now.Add(5 * time.Minute)}
	if db.Where("expires_at <= ?", now).Delete(&customerLoginFlow{}).Error != nil || db.Create(&flow).Error != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	portal.cookie(c, siteCustomerFlowCookie, browser, 300)
	claims, _ := json.Marshal(map[string]any{"id_token": map[string]any{"acr": map[string]any{"essential": true, "values": []string{portal.loginACR}}}})
	c.Redirect(http.StatusSeeOther, config.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(flow.Verifier),
		oauth2.SetAuthURLParam("acr_values", portal.loginACR), oauth2.SetAuthURLParam("claims", string(claims)),
		oauth2.SetAuthURLParam("max_age", strconv.Itoa(int(customerAuthAge/time.Second)))))
}

func (a API) completeCustomerLogin(c *gin.Context, portal *customerPortal) {
	fail := func(reason string) {
		global.GVA_LOG.Warn("Customer site login rejected", zap.String("reason", reason))
		c.Redirect(http.StatusSeeOther, portal.path+"?error=login")
	}
	browser, err := c.Cookie(siteCustomerFlowCookie)
	portal.cookie(c, siteCustomerFlowCookie, "", -1)
	state, code := c.Query("state"), c.Query("code")
	if err != nil || len(browser) != 43 || len(state) != 43 || len(code) == 0 || len(code) > 4096 {
		fail("browser transaction missing")
		return
	}
	ctx := oidc.ClientContext(c.Request.Context(), portal.http)
	db := a.service.DB.WithContext(ctx)
	now := time.Now().UTC()
	var flow customerLoginFlow
	match := db.Where("digest = ? AND browser = ? AND expires_at > ?", credentialDigest(state), credentialDigest(browser), now)
	if match.First(&flow).Error != nil {
		fail("browser transaction not found")
		return
	}
	removed := match.Delete(&customerLoginFlow{})
	if removed.Error != nil || removed.RowsAffected != 1 {
		fail("browser transaction already used")
		return
	}
	provider, config, err := portal.provider(ctx)
	if err != nil {
		fail("OIDC discovery")
		return
	}
	token, err := config.Exchange(ctx, code, oauth2.VerifierOption(flow.Verifier))
	if err != nil {
		fail("OIDC code exchange")
		return
	}
	raw, _ := token.Extra("id_token").(string)
	proof, err := provider.Verifier(&oidc.Config{ClientID: portal.ClientID}).Verify(ctx, raw)
	if err != nil || proof.Nonce != flow.Nonce || proof.Subject == "" || len(proof.Subject) > 191 {
		fail("OIDC nonce or token proof")
		return
	}
	var claims struct {
		ACR      string `json:"acr"`
		AZP      string `json:"azp"`
		AuthTime int64  `json:"auth_time"`
	}
	if proof.Claims(&claims) != nil || claims.ACR != portal.loginACR || claims.AZP != "" && claims.AZP != portal.ClientID || len(proof.Audience) > 1 && claims.AZP == "" {
		fail("OIDC client or ACR claim")
		return
	}
	authTime := time.Unix(claims.AuthTime, 0)
	until := authTime.Add(customerAuthAge)
	if !now.Before(until) || authTime.After(now.Add(30*time.Second)) {
		fail("Authentication proof expired")
		return
	}
	person, err := loadCustomerPerson(db, proof.Issuer, proof.Subject)
	if err != nil {
		fail("customer roster")
		return
	}
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil || runtime.VerifySubject(ctx, proof.Issuer, proof.Subject) != nil {
		fail("customer account disabled")
		return
	}
	secret, err := credentialSecret()
	if err != nil {
		fail("session credential")
		return
	}
	if db.Where("expires_at <= ?", now).Delete(&customerSiteSession{}).Error != nil ||
		db.Create(&customerSiteSession{Digest: credentialDigest(secret), PersonID: person.ID, ExpiresAt: until}).Error != nil {
		fail("session storage")
		return
	}
	portal.cookie(c, siteCustomerCookie, secret, int(until.Sub(now)/time.Second))
	c.Redirect(http.StatusSeeOther, portal.path)
}

func loadCustomerPerson(db *gorm.DB, issuer, subject string) (Person, error) {
	var person Person
	query := db.Model(&identity.IdentityAccount{}).Select("1").Where("issuer = ? AND subject = ? AND customer_employee = ? AND admin_user_id = 0", issuer, subject, true)
	err := db.Where("issuer = ? AND subject = ? AND kind = ? AND active = ? AND password_reset_pending = ? AND EXISTS (?)",
		issuer, subject, Employee, true, false, query).First(&person).Error
	if err != nil {
		return Person{}, ErrDenied
	}
	return person, nil
}

func customerSessionPerson(db *gorm.DB, sessionID string) (Person, error) {
	var session customerSiteSession
	if err := db.First(&session, "digest = ? AND expires_at > ?", sessionID, time.Now().UTC()).Error; err != nil {
		return Person{}, ErrDenied
	}
	person, err := personByID(db, session.PersonID)
	if err != nil {
		return Person{}, ErrDenied
	}
	return loadCustomerPerson(db, person.Issuer, person.Subject)
}

func (a API) customerActor(c *gin.Context) (Actor, error) {
	cookie, err := c.Cookie(siteCustomerCookie)
	if err != nil || len(cookie) != 43 {
		return Actor{}, ErrDenied
	}
	id := credentialDigest(cookie)
	person, err := customerSessionPerson(a.service.DB.WithContext(c.Request.Context()), id)
	if err != nil {
		return Actor{}, err
	}
	return Actor{SessionID: id, Issuer: person.Issuer, Subject: person.Subject}, nil
}
