package config

import (
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
)

// Identity centralizes identity accounts while retaining platform business permissions.
type Identity struct {
	RequireCompanyAdmission bool   `mapstructure:"require-company-admission" json:"require-company-admission" yaml:"require-company-admission"`
	ConsoleMFAACR           string `mapstructure:"console-mfa-acr" json:"console-mfa-acr" yaml:"console-mfa-acr"`
	AutoProvision           bool   `mapstructure:"auto-provision" json:"auto-provision" yaml:"auto-provision"`
	DefaultAuthorityID      uint   `mapstructure:"default-authority-id" json:"default-authority-id" yaml:"default-authority-id"`
	DevelopmentHTTPHost     string `mapstructure:"development-http-host" json:"development-http-host" yaml:"development-http-host"`
	AllowLoopbackHTTP       bool   `mapstructure:"allow-loopback-http" json:"allow-loopback-http" yaml:"allow-loopback-http"`
	Enabled                 bool   `mapstructure:"enabled" json:"enabled" yaml:"enabled"`
	Issuer                  string `mapstructure:"issuer" json:"issuer" yaml:"issuer"`
	ClientID                string `mapstructure:"client-id" json:"client-id" yaml:"client-id"`
	ClientSecret            string `mapstructure:"client-secret" json:"-" yaml:"client-secret"`
	ServiceClientID         string `mapstructure:"service-client-id" json:"service-client-id" yaml:"service-client-id"`
	ServiceClientSecret     string `mapstructure:"service-client-secret" json:"-" yaml:"service-client-secret"`
	DirectoryBaseURL        string `mapstructure:"directory-base-url" json:"-" yaml:"directory-base-url"`
	RedirectURL             string `mapstructure:"redirect-url" json:"redirect-url" yaml:"redirect-url"`
	LogoutRedirectURL       string `mapstructure:"logout-redirect-url" json:"logout-redirect-url" yaml:"logout-redirect-url"`
	FrontendURL             string `mapstructure:"frontend-url" json:"frontend-url" yaml:"frontend-url"`
	EncryptionKey           string `mapstructure:"encryption-key" json:"-" yaml:"encryption-key"`
}

// WithEnvironment also applies after config reload; YAML never needs to contain secrets.
func (c Identity) WithEnvironment() Identity {
	for name, target := range map[string]*string{
		"GVA_IDENTITY_CLIENT_SECRET":         &c.ClientSecret,
		"GVA_IDENTITY_SERVICE_CLIENT_SECRET": &c.ServiceClientSecret,
		"GVA_IDENTITY_ENCRYPTION_KEY":        &c.EncryptionKey,
		"GVA_IDENTITY_DIRECTORY_BASE_URL":    &c.DirectoryBaseURL,
	} {
		if v, ok := os.LookupEnv(name); ok {
			*target = v
		}
	}
	return c
}

func (c Identity) Validate(adminSigningKey string) error {
	if c.RequireCompanyAdmission && strings.TrimSpace(c.ConsoleMFAACR) == "" {
		return errors.New("公司中控准入必须配置 MFA 认证级别")
	}
	if c.AutoProvision && c.DefaultAuthorityID == 0 {
		return errors.New("自动建档需要配置新用户默认角色")
	}
	if !c.Enabled {
		return errors.New("统一身份认证未启用")
	}
	if c.DevelopmentHTTPHost != "" {
		ip := net.ParseIP(c.DevelopmentHTTPHost)
		if ip == nil || !ip.IsPrivate() {
			return errors.New("开发 HTTP 地址必须为显式配置的局域网 IP")
		}
	}
	for _, raw := range []string{c.Issuer, c.RedirectURL, c.FrontendURL, c.LogoutRedirectURL} {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || u.User != nil || !(u.Scheme == "https" || u.Scheme == "http" && c.AllowsHTTPHost(u.Hostname())) || u.RawQuery != "" {
			return errors.New("身份认证地址需要 HTTPS，或显式允许的开发 HTTP 地址，且不能含查询参数")
		}
	}
	issuer, _ := url.Parse(c.Issuer)
	if issuer.Fragment != "" || !strings.Contains(issuer.Path, "/realms/") || strings.HasSuffix(c.Issuer, "/") {
		return errors.New("Keycloak issuer 必须指向 realm，且不以斜杠结尾")
	}
	if c.DirectoryBaseURL != "" {
		admin, err := url.Parse(c.DirectoryBaseURL)
		realm := issuer.Path[strings.LastIndex(issuer.Path, "/realms/"):]
		if err != nil || admin.Hostname() == "" || admin.User != nil ||
			(admin.Scheme != "https" && admin.Scheme != "http") ||
			admin.RawQuery != "" || admin.ForceQuery || admin.Fragment != "" || admin.RawPath != "" ||
			!strings.HasSuffix(admin.Path, "/admin"+realm) {
			return errors.New("Keycloak 目录管理地址必须指向同一 realm 的管理 API")
		}
	}
	callback, _ := url.Parse(c.RedirectURL)
	frontend, _ := url.Parse(c.FrontendURL)
	logout, _ := url.Parse(c.LogoutRedirectURL)
	if callback.Fragment != "" || callback.Host != frontend.Host || callback.Scheme != frontend.Scheme || logout.Host != frontend.Host || logout.Scheme != frontend.Scheme {
		return errors.New("回调和前端必须使用同源部署，回调不能包含 fragment")
	}
	key, err := base64.StdEncoding.DecodeString(c.EncryptionKey)
	if err != nil || len(key) != 32 {
		return errors.New("身份令牌加密密钥必须为 Base64 编码的 32 字节随机密钥")
	}
	if c.ClientID == "" || c.ClientSecret == "" || c.ServiceClientID == "" || c.ServiceClientSecret == "" {
		return errors.New("Keycloak 客户端配置不完整")
	}
	if len(adminSigningKey) < 32 {
		return errors.New("后台签名密钥至少需要 32 字节")
	}
	return nil
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// AllowsHTTPHost limits the development exception to an explicitly configured host.
func (c Identity) AllowsHTTPHost(host string) bool {
	if c.AllowLoopbackHTTP && isLoopbackHost(host) {
		return true
	}
	ip := net.ParseIP(host)
	allowed := net.ParseIP(c.DevelopmentHTTPHost)
	return ip != nil && allowed != nil && ip.IsPrivate() && ip.Equal(allowed)
}
