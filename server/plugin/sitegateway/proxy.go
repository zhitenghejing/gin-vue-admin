package sitegateway

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxWriteBody   = 1 << 20
	maxCatalogBody = 8 << 20
	maxDraftBody   = 12 << 20
	maxUploadBody  = 64 << 20
)

var nativeResource = regexp.MustCompile(`^/(alert-cur-events(/[1-9][0-9]*)?|alert-rules(/(add|edit)/[1-9][0-9]*)?|targets(/list)?)$`)
var nativeAsset = regexp.MustCompile(`^/(assets|image|font|js|locales)/[A-Za-z0-9_@./-]+\.(js|mjs|css|woff2|ttf|svg|png|jpe?g|gif|webp|ico|json)$`)

var rulesByGroup = regexp.MustCompile(`^/api/n9e/busi-group/[1-9][0-9]*/alert-rules$`)
var ruleEditorMetadata = regexp.MustCompile(`^/api/n9e/proxy/[1-9][0-9]*/api/v1/(metadata|label/__name__/values)$`)
var eventByID = regexp.MustCompile(`^/api/n9e/alert-cur-event/[1-9][0-9]*$`)
var ruleByID = regexp.MustCompile(`^/api/n9e/alert-rule/[1-9][0-9]*(/pure)?$`)
var ruleEdit = regexp.MustCompile(`^/api/n9e/busi-group/[1-9][0-9]*/alert-rule/[1-9][0-9]*$`)
var groupPerm = regexp.MustCompile(`^/api/n9e/busi-group/[1-9][0-9]*/perm/(ro|rw)$`)
var siteLocalUpload = regexp.MustCompile(`^/api/n9e/(archives/[1-9][0-9]*/(files|assets)|topology(/[1-9][0-9]*/versions(/[1-9][0-9]*/preview)?)?|ops/sources)$`)
var siteLocalDraft = regexp.MustCompile(`^/api/n9e/archives/documents/[1-9][0-9]*/draft$`)
var siteLocalCatalogDraft = regexp.MustCompile(`^/api/n9e/collection/catalog/[1-9][0-9]*/(draft|publish)$`)
var siteLocalDashboard = regexp.MustCompile(`^/dashboards?/[1-9][0-9]*$`)

const terminalSocket = "/api/n9e/remote-access/terminal/socket"

// In the new mode Nightingale owns the exact operation and resource allowlist.
// The gateway only transports known site namespaces, never admin or service APIs.
func siteLocalRoute(method, route string) bool {
	if !canonicalSitePath(route) {
		return false
	}
	if strings.HasPrefix(route, "/api/cmdb/") {
		return nativeMethod(method)
	}
	if api, ok := strings.CutPrefix(route, "/api/n9e/"); ok {
		section, _, _ := strings.Cut(api, "/")
		switch section {
		case "auth", "config", "configs", "role", "roles", "role-operation", "user", "user-group", "user-groups", "users":
			return false
		}
		if strings.HasSuffix(route, "/members") && strings.HasPrefix(api, "busi-group/") ||
			strings.HasPrefix(api, "sso-") || strings.HasPrefix(api, "system/") {
			return false
		}
		return nativeMethod(method)
	}
	return method == http.MethodGet && siteLocalPage(route)
}

func canonicalSitePath(route string) bool {
	trimmed := strings.TrimSuffix(route, "/")
	return trimmed != "" && strings.HasPrefix(trimmed, "/") && !strings.Contains(trimmed, "\\") && path.Clean(trimmed) == trimmed
}

func siteLocalPage(route string) bool {
	if !canonicalSitePath(route) {
		return false
	}
	if route == "/help/notification-tpls" || route == "/help/notification-settings" {
		return true
	}
	page, _, _ := strings.Cut(route[1:], "/")
	switch page {
	case "alert-cur-events", "alert-his-events", "alert-mutes", "alert-rules", "alert-subscribes", "archives", "busi-groups",
		"chart", "chart-built-in", "collection", "components", "dashboard", "dashboards", "datasources", "embedded-products", "event-pipelines", "event-pipeline-executions",
		"job-task", "job-tasks", "job-tpls", "log", "metric", "metrics-built-in", "nightingale-ai", "notification-channels", "notification-rules",
		"notification-templates", "object", "ops", "recording-rules", "targets", "trace":
		return true
	default:
		return false
	}
}

func nativeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func allowedRoute(method, route string) bool {
	if strings.Contains(route, "\\") || (route != "/" && route != "/site/v17/" && route != path.Clean(route)) {
		return false
	}
	if method == http.MethodGet {
		switch route {
		case "/", "/landing", "/403", "/out-of-service", "/site/v17/", "/site/v17/login", "/site/v17/callback":
			return true
		}
		if nativeAsset.MatchString(route) || nativeResource.MatchString(route) {
			return true
		}
	}
	return nativeAPIRoute(method, route)
}

func nativeAPIRoute(method, route string) bool {
	switch method {
	case http.MethodGet:
		switch route {
		case "/api/n9e/site-info", "/api/n9e/install-date", "/api/n9e/self/profile",
			"/api/n9e/self/perms", "/api/n9e/versions", "/api/n9e/datasource/brief",
			"/api/n9e/busi-groups", "/api/n9e/targets", "/api/n9e/targets/stats",
			"/api/n9e/landing/alerts", "/api/n9e/landing/alert-transitions", "/api/n9e/targets/device-metrics",
			"/api/n9e/agents/categraf/meta", "/api/n9e/collection/features",
			"/api/n9e/alert-cur-events/list", "/api/n9e/busi-groups/alert-rules",
			"/api/n9e/alert-rules/callbacks", "/api/n9e/timezones", "/api/n9e/notify-channels", "/api/n9e/user-groups", "/api/n9e/notify-rules":
			return true
		}
		return ruleEditorMetadata.MatchString(route) || eventByID.MatchString(route) || rulesByGroup.MatchString(route) || ruleByID.MatchString(route) || groupPerm.MatchString(route)
	case http.MethodPost:
		return rulesByGroup.MatchString(route) || route == "/api/n9e/auth/logout" || route == "/api/n9e/datasource/query"
	case http.MethodPut:
		return ruleEdit.MatchString(route) || route == "/api/n9e/busi-group/alert-rule/validate" || route == "/api/n9e/targets/note"
	case http.MethodDelete:
		return rulesByGroup.MatchString(route)
	default:
		return false
	}
}

func (p peerClient) call(ctx context.Context, path string, payload any, expected int, result any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return errControlUnavailable
	}
	u := *p.origin
	u.Path = path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return errControlUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.http.Do(req)
	if err != nil {
		return errControlUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != expected {
		if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusGone {
			return errControlDenied
		}
		return errControlUnavailable
	}
	if result == nil {
		return nil
	}
	value, err := io.ReadAll(io.LimitReader(resp.Body, 16385))
	if err != nil || len(value) > 16384 || json.Unmarshal(value, result) != nil {
		return errControlUnavailable
	}
	return nil
}

func (g *Gateway) forward(w http.ResponseWriter, r *http.Request) {
	if len(r.URL.RawQuery) > 8192 {
		http.Error(w, "请求参数超过限制", http.StatusRequestURITooLong)
		return
	}
	websocket := strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
	if (r.Method != http.MethodGet || websocket) && r.Header.Get("Origin") != g.origin.String() {
		http.Error(w, "请求来源未获准", http.StatusForbidden)
		return
	}
	session, hash, ok := g.currentSession(r)
	if !ok {
		http.Error(w, "远程会话已失效，请从中控重新进入", http.StatusUnauthorized)
		return
	}
	local := session.WebScope == siteLocalScope
	if r.Header.Get("Upgrade") != "" && (!local || !websocket || r.Method != http.MethodGet || r.URL.Path != terminalSocket) {
		http.NotFound(w, r)
		return
	}
	if !websocket && r.URL.Path == terminalSocket {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/api/n9e/auth/logout" {
		clearCookie(w, remoteCookie)
		// Clear this entry whether or not the upstream is presently reachable.
		g.forgetSession(w, hash)
	}
	control, night := g.peers()
	if err := control.call(r.Context(), "/api/site-control/gateway/check", session, http.StatusNoContent, nil); err != nil {
		if errors.Is(err, errControlDenied) {
			g.forgetSession(w, hash)
		}
		writeControlError(w, err)
		return
	}
	body, err := readRequestBody(w, r, local)
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			http.Error(w, "请求体超过限制", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "无效的远程操作请求", http.StatusBadRequest)
		return
	}
	u := *night.origin
	u.Path, u.RawQuery = r.URL.Path, r.URL.RawQuery
	ctx := r.Context()
	if local {
		var cancel context.CancelFunc
		ctx, cancel = g.watchAccess(ctx, session)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, u.String(), bytes.NewReader(body))
	if err != nil {
		http.Error(w, "无法创建站点请求", http.StatusBadRequest)
		return
	}
	// Rebuild the upstream request; never trust browser Authorization, identity
	// headers, forwarding headers or the gateway's own cookies.
	for _, field := range []string{"Content-Type", "If-Match", "Accept", "Accept-Language", "Range"} {
		if value := r.Header.Get(field); value != "" {
			req.Header.Set(field, value)
		}
	}
	if r.Header.Get("Origin") == g.origin.String() {
		req.Header.Set("Origin", g.origin.String())
	}
	for _, cookie := range r.Cookies() {
		if nightCookie(cookie.Name) {
			req.AddCookie(cookie)
		}
	}
	if err := g.sign(req, session, body); err != nil {
		http.Error(w, "无法签发站点请求", http.StatusServiceUnavailable)
		return
	}
	if websocket {
		g.forwardTerminal(w, r, req, night)
		return
	}
	httpClient := *night.http
	var stopHeaderTimeout func() bool
	if local {
		// Keep the existing response-header deadline. Once an authorized
		// response has started, streams and downloads may outlive it.
		headerContext, cancel := context.WithCancel(ctx)
		defer cancel()
		stopHeaderTimeout = time.AfterFunc(headerTimeout(night), cancel).Stop
		httpClient.Timeout = 0
		req = req.WithContext(headerContext)
	}
	resp, err := httpClient.Do(req)
	if stopHeaderTimeout != nil {
		stopHeaderTimeout()
	}
	if err != nil {
		http.Error(w, "站点暂不可用", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if location := resp.Header.Get("Location"); location != "" {
		if !g.allowedLocation(location, local) {
			http.Error(w, "站点返回了不受支持的跳转", http.StatusBadGateway)
			return
		}
		w.Header().Set("Location", location)
	}
	for _, field := range []string{"Content-Type", "Content-Security-Policy", "Content-Disposition", "Content-Range", "Accept-Ranges"} {
		for _, value := range resp.Header.Values(field) {
			w.Header().Add(field, value)
		}
	}
	for _, cookie := range resp.Cookies() {
		if nightCookie(cookie.Name) && cookie.Path == "/" && cookie.Domain == "" && cookie.HttpOnly && cookie.Secure {
			http.SetCookie(w, cookie)
		}
	}
	w.Header().Set("X-Request-ID", session.RequestID)
	if local && r.Method == http.MethodGet && resp.StatusCode == http.StatusOK && siteLocalDashboard.MatchString(r.URL.Path) {
		if media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); media == "text/html" {
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		}
	}
	w.WriteHeader(resp.StatusCode)
	if local && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		copyEventStream(w, resp.Body)
		return
	}
	_, _ = io.Copy(w, resp.Body)
}

func readRequestBody(w http.ResponseWriter, r *http.Request, local bool) ([]byte, error) {
	hasStream := r.Body != nil && r.Body != http.NoBody
	if r.Method == http.MethodGet {
		// HTTP/2 can provide a body stream even when the request has no payload.
		if hasStream {
			var probe [1]byte
			if _, err := io.ReadFull(r.Body, probe[:]); err != io.EOF {
				return nil, errors.New("unexpected body")
			}
		}
		return nil, nil
	}
	if !hasStream {
		return nil, nil
	}
	if r.URL.Path == "/api/n9e/auth/logout" && r.ContentLength == 0 {
		return nil, nil
	}
	contentType, params, typeErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	multipart := local && r.Method == http.MethodPost && siteLocalUpload.MatchString(r.URL.Path) &&
		contentType == "multipart/form-data" && params["boundary"] != ""
	limit := int64(maxWriteBody)
	if multipart {
		limit = maxUploadBody
	} else if local && contentType == "application/json" && r.Method == http.MethodPut {
		switch {
		case siteLocalDraft.MatchString(r.URL.Path):
			limit = maxDraftBody
		case siteLocalCatalogDraft.MatchString(r.URL.Path):
			limit = maxCatalogBody
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || len(body) == 0 {
		return body, err
	}
	if typeErr != nil || contentType != "application/json" && !multipart || r.Header.Get("Content-Encoding") != "" {
		return nil, errors.New("unsupported request body")
	}
	return body, nil
}

func nightCookie(name string) bool {
	return name == "__Host-v17_night_flow" || name == "__Host-v17_night"
}

func (g *Gateway) allowedLocation(value string, local bool) bool {
	u, err := url.Parse(value)
	if err != nil || u.User != nil || u.Opaque != "" || u.Fragment != "" || u.RawPath != "" || strings.HasPrefix(value, "//") {
		return false
	}
	if u.IsAbs() {
		if u.Scheme != "https" {
			return false
		}
		if strings.EqualFold(u.Host, g.issuer.Host) && u.Path == g.issuer.Path+"/protocol/openid-connect/auth" {
			return true
		}
		if !strings.EqualFold(u.Host, g.origin.Host) {
			return false
		}
	}
	return u.Path == "/" || u.Path == "/landing" || u.Path == "/site/v17/" || u.Path == "/site/v17/login" ||
		u.Path == "/site/v17/callback" || local && siteLocalPage(u.Path)
}

func (g *Gateway) sign(r *http.Request, s session, body []byte) error {
	actor := struct {
		SiteID    string `json:"siteId"`
		TenantID  string `json:"tenantId"`
		PersonID  string `json:"personId"`
		GrantID   string `json:"grantId"`
		Version   uint64 `json:"version"`
		Channel   string `json:"channel"`
		Issuer    string `json:"issuer"`
		Subject   string `json:"subject"`
		RequestID string `json:"requestId"`
	}{s.SiteID, s.TenantID, s.PersonID, s.GrantID, s.GrantVersion, "web", s.Issuer, s.Subject, s.RequestID}
	payload, err := json.Marshal(actor)
	if err != nil {
		return err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	timestamp := strconv.FormatInt(g.clock().Unix(), 10)
	nonce, err := random()
	if err != nil {
		return err
	}
	checksum := sha256.Sum256(body)
	input := strings.Join([]string{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, hex.EncodeToString(checksum[:]), encoded, timestamp, nonce}, "\n")
	mac := hmac.New(sha256.New, g.signingKey)
	_, _ = mac.Write([]byte(input))
	r.Header.Set("X-V17-Actor", encoded)
	r.Header.Set("X-V17-Time", timestamp)
	r.Header.Set("X-V17-Nonce", nonce)
	r.Header.Set("X-V17-Signature", base64.RawURLEncoding.EncodeToString(mac.Sum(nil)))
	return nil
}
