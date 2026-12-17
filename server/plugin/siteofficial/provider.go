package siteofficial

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
)

var errProvider = errors.New("公众号平台暂不可用")

type Template = sitecontrol.WechatTemplate

type App struct {
	AppID      string     `json:"appId"`
	Label      string     `json:"label"`
	SecretFile string     `json:"secretFile"`
	Origin     string     `json:"origin"`
	MiniAppID  string     `json:"miniAppId"`
	Templates  []Template `json:"templates"`
	secret     string
}

var wxAppID = regexp.MustCompile(`^wx[[:alnum:]]{8,48}$`)
var wxField = regexp.MustCompile(`^(keyword|thing|first)[0-9]{0,3}$`)

func loadApps(path string) (map[string]App, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 256<<10 {
		return nil, errors.New("公众号配置需保存为私有 JSON 文件")
	}
	var definitions []App
	decoder := json.NewDecoder(io.LimitReader(file, 256<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&definitions); err != nil {
		return nil, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("公众号设置包含多余数据")
	}
	apps := make(map[string]App, len(definitions))
	for _, app := range definitions {
		u, err := url.Parse(app.Origin)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
			u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || u.Path != "" ||
			!wxAppID.MatchString(app.AppID) || !wxAppID.MatchString(app.MiniAppID) ||
			strings.TrimSpace(app.Label) == "" || len(app.Templates) == 0 {
			return nil, errors.New("公众号配置无效")
		}
		if _, duplicate := apps[app.AppID]; duplicate {
			return nil, errors.New("公众号配置存在重复 AppID")
		}
		var templateIDs []string
		for _, template := range app.Templates {
			if len(template.ID) == 0 || len(template.ID) > 100 || !wxField.MatchString(template.SummaryField) ||
				slices.Contains(templateIDs, template.ID) {
				return nil, errors.New("公众号模板配置无效")
			}
			templateIDs = append(templateIDs, template.ID)
		}
		secretInfo, err := os.Stat(app.SecretFile)
		if err != nil || !secretInfo.Mode().IsRegular() || secretInfo.Mode().Perm()&0077 != 0 || secretInfo.Size() > 1024 {
			return nil, errors.New("公众号凭据需保存为私有文件")
		}
		secret, err := os.ReadFile(app.SecretFile)
		if err != nil || len(secret) > 1024 || strings.TrimSpace(string(secret)) == "" {
			return nil, errors.New("公众号凭据文件无法读取")
		}
		app.secret = strings.TrimSpace(string(secret))
		apps[app.AppID] = app
	}
	if len(apps) == 0 {
		return nil, errors.New("未配置可用公众号")
	}
	return apps, nil
}

func (a App) template(id string) (Template, bool) {
	for _, template := range a.Templates {
		if template.ID == id {
			return template, true
		}
	}
	return Template{}, false
}

func (a App) callback() string { return a.Origin + "/api/site-official/callback" }

const oauthStart = "https://open.weixin.qq.com/connect/oauth2/authorize"
const wxAPI = "https://api.weixin.qq.com"

func (a App) oauthURL(state string) string {
	values := url.Values{
		"appid": {a.AppID}, "redirect_uri": {a.callback()}, "response_type": {"code"},
		"scope": {"snsapi_base"}, "state": {state},
	}
	return oauthStart + "?" + values.Encode() + "#wechat_redirect"
}

type accessToken struct {
	secretHash [sha256.Size]byte
	value      string
	expiresAt  time.Time
}

type Provider struct {
	client *http.Client
	mu     sync.Mutex
	tokens map[string]accessToken
}

func newProvider() *Provider {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Provider{
		client: &http.Client{
			Timeout: 12 * time.Second, Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		tokens: make(map[string]accessToken),
	}
}

func (p *Provider) request(ctx context.Context, method, path string, values url.Values, input, output any) error {
	endpoint := wxAPI + path
	if len(values) > 0 {
		endpoint += "?" + values.Encode()
	}
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return errProvider
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return errProvider
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := p.client.Do(req)
	if err != nil {
		// Errors may embed OAuth credentials in a URL.
		return errProvider
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errProvider
	}
	return json.NewDecoder(io.LimitReader(res.Body, 256<<10)).Decode(output)
}

func (p *Provider) openID(ctx context.Context, app App, code string) (string, error) {
	var answer struct {
		OpenID  string `json:"openid"`
		ErrCode int    `json:"errcode"`
	}
	values := url.Values{"appid": {app.AppID}, "secret": {app.secret}, "code": {code}, "grant_type": {"authorization_code"}}
	if err := p.request(ctx, http.MethodGet, "/sns/oauth2/access_token", values, nil, &answer); err != nil ||
		answer.ErrCode != 0 || answer.OpenID == "" || len(answer.OpenID) > 128 {
		return "", errProvider
	}
	return answer.OpenID, nil
}

func (p *Provider) token(ctx context.Context, app App) (string, error) {
	p.mu.Lock()
	cached := p.tokens[app.AppID]
	p.mu.Unlock()
	fingerprint := sha256.Sum256([]byte(app.secret))
	if cached.secretHash == fingerprint && time.Now().Before(cached.expiresAt) {
		return cached.value, nil
	}
	var answer struct {
		Token   string `json:"access_token"`
		Expires int    `json:"expires_in"`
		ErrCode int    `json:"errcode"`
	}
	values := url.Values{"appid": {app.AppID}, "secret": {app.secret}, "grant_type": {"client_credential"}}
	if err := p.request(ctx, http.MethodGet, "/cgi-bin/token", values, nil, &answer); err != nil ||
		answer.ErrCode != 0 || answer.Token == "" || answer.Expires <= 0 {
		return "", errProvider
	}
	ttl := min(answer.Expires, 7200)
	p.mu.Lock()
	p.tokens[app.AppID] = accessToken{secretHash: fingerprint, value: answer.Token, expiresAt: time.Now().Add(time.Duration(ttl*9/10) * time.Second)}
	p.mu.Unlock()
	return answer.Token, nil
}

func (p *Provider) following(ctx context.Context, app App, openID string) (bool, error) {
	token, err := p.token(ctx, app)
	if err != nil {
		return false, err
	}
	var answer struct {
		OpenID    string `json:"openid"`
		Subscribe int    `json:"subscribe"`
		ErrCode   int    `json:"errcode"`
	}
	values := url.Values{"access_token": {token}, "openid": {openID}}
	if err := p.request(ctx, http.MethodGet, "/cgi-bin/user/info", values, nil, &answer); err != nil ||
		answer.ErrCode != 0 || answer.OpenID != openID {
		return false, errProvider
	}
	return answer.Subscribe == 1, nil
}

type uncertainSend struct{}

func (uncertainSend) Error() string { return "公众号发送结果未知" }

func (p *Provider) send(ctx context.Context, app App, template Template, openID, summary, ref, deliveryID string) error {
	token, err := p.token(ctx, app)
	if err != nil {
		return err
	}
	runes := []rune(strings.Join(strings.Fields(summary), " "))
	if len(runes) > 20 {
		runes = runes[:20]
	}
	message := map[string]any{
		"touser": openID, "template_id": template.ID, "client_msg_id": deliveryID,
		"miniprogram": map[string]string{"appid": app.MiniAppID, "pagepath": "pages/alerts/index?ref=" + url.QueryEscape(ref)},
		"data":        map[string]map[string]string{template.SummaryField: {"value": string(runes)}},
	}
	var answer struct {
		ErrCode *int  `json:"errcode"`
		ID      int64 `json:"msgid"`
	}
	if err := p.request(ctx, http.MethodPost, "/cgi-bin/message/template/send",
		url.Values{"access_token": {token}}, message, &answer); err != nil || answer.ErrCode == nil {
		return uncertainSend{}
	}
	if *answer.ErrCode != 0 || answer.ID == 0 {
		return fmt.Errorf("公众号平台拒绝发送（%d）", *answer.ErrCode)
	}
	return nil
}
