package system

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/config"
)

var (
	ErrIdentityRefreshBusy   = errors.New("登录态正在刷新，请稍后重试")
	ErrIdentityDenied        = errors.New("身份或登录状态无效")
	ErrIdentityUnavailable   = errors.New("统一身份服务暂不可用")
	ErrIdentityUsernameTaken = errors.New("该用户名已被使用")
)

type directoryCredential struct {
	Type      string `json:"type"`
	Value     string `json:"value"`
	Temporary bool   `json:"temporary"`
}

type directoryUser struct {
	RequiredActions []string              `json:"requiredActions,omitempty"`
	Credentials     []directoryCredential `json:"credentials,omitempty"`
	ID              string                `json:"id"`
	Username        string                `json:"username"`
	Enabled         bool                  `json:"enabled"`
	EmailVerified   bool                  `json:"emailVerified"`
	LastName        string                `json:"lastName"`
	Email           string                `json:"email"`
	FirstName       string                `json:"firstName"`
	Attributes      map[string][]string   `json:"attributes,omitempty"`
}

type identityDirectory interface {
	User(context.Context, string) (directoryUser, error)
	Create(context.Context, directoryUser) (directoryUser, error)
	Update(context.Context, directoryUser) error
	EndSessions(context.Context, string) error
}

type keycloakDirectory struct {
	cfg         config.Identity
	client      *http.Client
	mu          sync.Mutex
	accessToken string
	expiresAt   time.Time
}

func (d *keycloakDirectory) token(ctx context.Context) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Now().Add(15 * time.Second).Before(d.expiresAt) {
		return d.accessToken, nil
	}
	values := url.Values{"grant_type": {"client_credentials"}, "client_id": {d.cfg.ServiceClientID}, "client_secret": {d.cfg.ServiceClientSecret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.cfg.Issuer+"/protocol/openid-connect/token", strings.NewReader(values.Encode()))
	if err != nil {
		return "", ErrIdentityUnavailable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := d.client.Do(req)
	if err != nil {
		return "", ErrIdentityUnavailable
	}
	defer resp.Body.Close()
	var result struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil || result.AccessToken == "" {
		return "", ErrIdentityUnavailable
	}
	d.accessToken = result.AccessToken
	d.expiresAt = time.Now().Add(time.Duration(result.ExpiresIn) * time.Second)
	return d.accessToken, nil
}

func (d *keycloakDirectory) request(ctx context.Context, method, path string, body any, result any) (int, string, error) {
	token, err := d.token(ctx)
	if err != nil {
		return 0, "", err
	}
	base := d.cfg.DirectoryBaseURL
	if base == "" {
		pos := strings.LastIndex(d.cfg.Issuer, "/realms/")
		if pos < 0 {
			return 0, "", ErrIdentityUnavailable
		}
		base = d.cfg.Issuer[:pos] + "/admin" + d.cfg.Issuer[pos:]
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, "", err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, reader)
	if err != nil {
		return 0, "", ErrIdentityUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		return 0, "", ErrIdentityUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, "", ErrIdentityUnavailable
	}
	if result != nil && json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(result) != nil {
		return resp.StatusCode, "", ErrIdentityUnavailable
	}
	return resp.StatusCode, resp.Header.Get("Location"), nil
}

func (d *keycloakDirectory) User(ctx context.Context, subject string) (directoryUser, error) {
	var user directoryUser
	status, _, err := d.request(ctx, http.MethodGet, "/users/"+url.PathEscape(subject), nil, &user)
	if status == http.StatusNotFound {
		return user, ErrIdentityDenied
	}
	if err != nil {
		return user, err
	}
	if user.ID != subject || !user.Enabled {
		return user, ErrIdentityDenied
	}
	return user, nil
}

func (d *keycloakDirectory) Create(ctx context.Context, user directoryUser) (directoryUser, error) {
	if taken, err := d.usernameTaken(ctx, user.Username); err != nil {
		return user, err
	} else if taken {
		return user, ErrIdentityUsernameTaken
	}
	created, status, err := d.create(ctx, user)
	if status == http.StatusConflict {
		if taken, lookupErr := d.usernameTaken(ctx, user.Username); lookupErr == nil && taken {
			return user, ErrIdentityUsernameTaken
		}
		return user, errors.New("身份账号或邮箱已被使用")
	}
	if err != nil {
		return user, err
	}
	return created, nil
}

func (d *keycloakDirectory) usernameTaken(ctx context.Context, username string) (bool, error) {
	query := url.Values{"username": {username}, "exact": {"true"}, "max": {"1"}}
	var matches []directoryUser
	_, _, err := d.request(ctx, http.MethodGet, "/users?"+query.Encode(), nil, &matches)
	return len(matches) > 0, err
}

func (d *keycloakDirectory) create(ctx context.Context, user directoryUser) (directoryUser, int, error) {
	status, location, err := d.request(ctx, http.MethodPost, "/users", user, nil)
	if err != nil {
		return directoryUser{}, status, err
	}
	u, err := url.Parse(location)
	if err != nil || u.Path == "" {
		return directoryUser{}, status, ErrIdentityUnavailable
	}
	parts := strings.Split(strings.TrimRight(u.Path, "/"), "/")
	user.ID = parts[len(parts)-1]
	user.Credentials = nil
	if user.ID == "" {
		return directoryUser{}, status, ErrIdentityUnavailable
	}
	return user, status, nil
}

func (d *keycloakDirectory) Update(ctx context.Context, user directoryUser) error {
	_, _, err := d.request(ctx, http.MethodPut, "/users/"+url.PathEscape(user.ID), user, nil)
	return err
}

func (d *keycloakDirectory) EndSessions(ctx context.Context, subject string) error {
	_, _, err := d.request(ctx, http.MethodPost, "/users/"+url.PathEscape(subject)+"/logout", nil, nil)
	return err
}
