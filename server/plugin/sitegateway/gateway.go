package sitegateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	flowCookie     = "__Host-v17_gateway_flow"
	sessionCookie  = "__Host-v17_gateway"
	remoteCookie   = "__Host-v17_remote"
	loginLifetime  = 2 * time.Minute
	maxEntries     = 4096
	siteLocalScope = "site-local"
)

var identifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

type loginFlow struct {
	browserHash string
	launch      string
	nonce       string
	verifier    string
	expiresAt   time.Time
}

type grant struct {
	SiteID       string    `json:"siteId"`
	TenantID     string    `json:"tenantId"`
	PersonID     string    `json:"personId"`
	GrantID      string    `json:"grantId"`
	GrantVersion uint64    `json:"grantVersion"`
	WebScope     string    `json:"webScope,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt"`
	RequestID    string    `json:"requestId"`
}

type session struct {
	grant
	Issuer    string    `json:"issuer"`
	Subject   string    `json:"subject"`
	authUntil time.Time `json:"-"`
}

// Gateway owns the independent browser OIDC session and the site transport.
// The console remains the authority for every remote Web grant.
type Gateway struct {
	origin            *url.URL
	nightingaleOrigin string
	issuer            *url.URL
	siteID            string
	requiredACR       string
	maxAge            time.Duration
	signingKey        []byte
	clock             func() time.Time
	peerMu            sync.RWMutex
	control           peerClient
	night             peerClient
	oidcClient        *http.Client
	oauth             oauth2.Config
	verify            func(context.Context, string) (*oidc.IDToken, error)

	mu       sync.Mutex
	flows    map[string]loginFlow
	sessions map[string]session
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	if !strings.EqualFold(g.origin.Host, r.Host) || r.URL.RawPath != "" || r.URL.IsAbs() {
		http.NotFound(w, r)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/access/start":
		g.start(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/access/callback":
		g.callback(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/site/v17/session-ended":
		clearCookie(w, remoteCookie)
		clearCookie(w, sessionCookie)
		_, _ = w.Write([]byte("夜莺访问已结束。请回中控的「我的客户」重新进入。"))
	case allowedRoute(r.Method, r.URL.Path) || g.siteLocalRouteAllowed(r):
		g.forward(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (g *Gateway) siteLocalRouteAllowed(r *http.Request) bool {
	if !siteLocalRoute(r.Method, r.URL.Path) {
		return false
	}
	session, _, ok := g.currentSession(r)
	return ok && session.WebScope == siteLocalScope
}

func (g *Gateway) start(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	launch := query.Get("launch")
	if err != nil || len(query) != 1 || len(query["launch"]) != 1 || !validIdentifier(launch) || len(launch) < 16 {
		http.Error(w, "从中控重新发起站点访问", http.StatusBadRequest)
		return
	}
	state, err := random()
	if err != nil {
		http.Error(w, "无法启动验证", http.StatusServiceUnavailable)
		return
	}
	browser, err := random()
	if err != nil {
		http.Error(w, "无法启动验证", http.StatusServiceUnavailable)
		return
	}
	nonce, err := random()
	if err != nil {
		http.Error(w, "无法启动验证", http.StatusServiceUnavailable)
		return
	}
	verifier, err := random()
	if err != nil {
		http.Error(w, "无法启动验证", http.StatusServiceUnavailable)
		return
	}
	now := g.clock()
	flow := loginFlow{browserHash: digest(browser), launch: launch, nonce: nonce, verifier: verifier, expiresAt: now.Add(loginLifetime)}
	g.mu.Lock()
	for hash, previous := range g.flows {
		if !now.Before(previous.expiresAt) {
			delete(g.flows, hash)
		}
	}
	if len(g.flows) >= maxEntries {
		g.mu.Unlock()
		http.Error(w, "验证入口暂忙", http.StatusTooManyRequests)
		return
	}
	g.flows[digest(state)] = flow
	g.mu.Unlock()
	setCookie(w, flowCookie, browser, flow.expiresAt, int(loginLifetime/time.Second))
	claims, _ := json.Marshal(map[string]any{"id_token": map[string]any{
		"acr": map[string]any{"essential": true, "values": []string{g.requiredACR}},
	}})
	target := g.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("claims", string(claims)),
		oauth2.SetAuthURLParam("acr_values", g.requiredACR),
		oauth2.SetAuthURLParam("prompt", "none"),
		oauth2.SetAuthURLParam("max_age", strconv.FormatInt(int64(g.maxAge/time.Second), 10)))
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (g *Gateway) callback(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	state, code := query.Get("state"), query.Get("code")
	if err != nil || len(query["state"]) != 1 || !validIdentifier(state) || len(query["code"])+len(query["error"]) != 1 ||
		(len(query["code"]) == 1 && (len(code) == 0 || len(code) > 4096)) {
		http.Error(w, "无法完成统一身份验证，请从中控重新进入", http.StatusUnauthorized)
		return
	}
	browser, err := r.Cookie(flowCookie)
	if err != nil {
		http.Error(w, "本次访问验证已失效", http.StatusUnauthorized)
		return
	}
	flow, ok := g.takeFlow(state, browser.Value)
	if !ok {
		http.Error(w, "本次访问验证已失效", http.StatusUnauthorized)
		return
	}
	clearCookie(w, flowCookie)
	if len(query["error"]) == 1 {
		switch query.Get("error") {
		case "login_required", "interaction_required", "consent_required", "account_selection_required":
			requireConsoleSignIn(w)
		default:
			http.Error(w, "无法完成统一身份验证，请从中控重新进入", http.StatusUnauthorized)
		}
		return
	}
	ctx := oidc.ClientContext(r.Context(), g.oidcClient)
	tokens, err := g.oauth.Exchange(ctx, code, oauth2.VerifierOption(flow.verifier))
	if err != nil {
		http.Error(w, "无法完成统一身份验证", http.StatusUnauthorized)
		return
	}
	raw, _ := tokens.Extra("id_token").(string)
	claim, err := g.verify(ctx, raw)
	authUntil, verified := g.verifiedMFA(claim, flow.nonce)
	if err != nil {
		http.Error(w, "无法验证统一身份，请从中控重新进入", http.StatusUnauthorized)
		return
	}
	if !verified {
		requireConsoleSignIn(w)
		return
	}
	// OIDC authentication alone never permits entry. The control plane will
	// consume this launch only for its original employee, site and active grant.
	var approved grant
	control, _ := g.peers()
	err = control.call(r.Context(), "/api/site-control/gateway/consume", map[string]string{
		"launch": flow.launch, "siteId": g.siteID, "issuer": claim.Issuer, "subject": claim.Subject,
	}, http.StatusOK, &approved)
	if err != nil {
		writeControlError(w, err)
		return
	}
	now := g.clock()
	if !approved.valid(g.siteID, now) {
		http.Error(w, "当前站点访问未获准", http.StatusForbidden)
		return
	}
	s := session{grant: approved, Issuer: claim.Issuer, Subject: claim.Subject, authUntil: authUntil}
	if approved.ExpiresAt.Before(s.authUntil) {
		s.authUntil = approved.ExpiresAt
	}
	cookie, err := random()
	if err != nil || !g.rememberSession(r, cookie, s) {
		http.Error(w, "站点访问会话暂不可用", http.StatusServiceUnavailable)
		return
	}
	setCookie(w, sessionCookie, cookie, s.authUntil, max(1, int(s.authUntil.Sub(now)/time.Second)))
	setCookie(w, remoteCookie, "1", now.Add(8*time.Hour), int((8*time.Hour)/time.Second))
	http.Redirect(w, r, "/site/v17/login", http.StatusSeeOther)
}

func requireConsoleSignIn(w http.ResponseWriter) {
	http.Error(w, "当前统一身份会话需要重新认证。请回中控重新登录。如果中控仍显示已登录，请先退出，再点击「统一身份登录」。", http.StatusUnauthorized)
}

func (g *Gateway) takeFlow(state, browser string) (loginFlow, bool) {
	hash := digest(state)
	g.mu.Lock()
	defer g.mu.Unlock()
	txn, found := g.flows[hash]
	if !found || !g.clock().Before(txn.expiresAt) || subtle.ConstantTimeCompare([]byte(txn.browserHash), []byte(digest(browser))) != 1 {
		return loginFlow{}, false
	}
	delete(g.flows, hash)
	return txn, true
}

func (g *Gateway) verifiedMFA(claim *oidc.IDToken, nonce string) (time.Time, bool) {
	if claim == nil || claim.Subject == "" || len(claim.Subject) > 191 || claim.Issuer != g.issuer.String() || subtle.ConstantTimeCompare([]byte(claim.Nonce), []byte(nonce)) != 1 {
		return time.Time{}, false
	}
	var extra struct {
		ACR      string `json:"acr"`
		AZP      string `json:"azp"`
		AuthTime int64  `json:"auth_time"`
	}
	if claim.Claims(&extra) != nil || extra.ACR != g.requiredACR || extra.AuthTime <= 0 || (extra.AZP != "" && extra.AZP != g.oauth.ClientID) || (len(claim.Audience) > 1 && extra.AZP == "") {
		return time.Time{}, false
	}
	now := g.clock()
	auth := time.Unix(extra.AuthTime, 0)
	deadline := auth.Add(g.maxAge)
	// The signed ID token is the proof used to open this session. Every
	// proxied request still checks the original console session and site grant.
	return deadline, now.Before(claim.Expiry) && !auth.After(now.Add(30*time.Second)) && now.Before(deadline)
}

func (g *Gateway) rememberSession(r *http.Request, cookie string, s session) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.clock()
	for hash, previous := range g.sessions {
		if !now.Before(previous.authUntil) {
			delete(g.sessions, hash)
		}
	}
	if previous, err := r.Cookie(sessionCookie); err == nil {
		delete(g.sessions, digest(previous.Value))
	}
	if len(g.sessions) >= maxEntries || !now.Before(s.authUntil) {
		return false
	}
	g.sessions[digest(cookie)] = s
	return true
}

func (g *Gateway) currentSession(r *http.Request) (session, string, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || !validIdentifier(cookie.Value) {
		return session{}, "", false
	}
	hash := digest(cookie.Value)
	g.mu.Lock()
	defer g.mu.Unlock()
	s, found := g.sessions[hash]
	if !found || !g.clock().Before(s.authUntil) {
		delete(g.sessions, hash)
		return session{}, "", false
	}
	return s, hash, true
}

func (g *Gateway) forgetSession(w http.ResponseWriter, hash string) {
	g.mu.Lock()
	delete(g.sessions, hash)
	g.mu.Unlock()
	clearCookie(w, sessionCookie)
}

func (g grant) valid(site string, now time.Time) bool {
	return g.SiteID == site && validIdentifier(g.TenantID) && validIdentifier(g.PersonID) && validIdentifier(g.GrantID) &&
		validIdentifier(g.RequestID) && g.GrantVersion > 0 && now.Before(g.ExpiresAt) && (g.WebScope == "" || g.WebScope == siteLocalScope)
}

func random() (string, error) {
	var bytes [32]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes[:]), nil
}

func digest(value string) string {
	result := sha256.Sum256([]byte(value))
	return hex.EncodeToString(result[:])
}

func validIdentifier(value string) bool { return identifier.MatchString(value) }

func setCookie(w http.ResponseWriter, name, value string, expiry time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", Expires: expiry,
		MaxAge: maxAge, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

func clearCookie(w http.ResponseWriter, name string) {
	setCookie(w, name, "", time.Unix(0, 0), -1)
}

var errControlUnavailable = errors.New("site control is unavailable")
var errControlDenied = errors.New("site control denied the requested grant")

func writeControlError(w http.ResponseWriter, err error) {
	if errors.Is(err, errControlUnavailable) {
		http.Error(w, "站点授权暂不可用，请稍后重试", http.StatusServiceUnavailable)
		return
	}
	http.Error(w, "当前站点访问未获准，请从中控重新进入", http.StatusForbidden)
}
