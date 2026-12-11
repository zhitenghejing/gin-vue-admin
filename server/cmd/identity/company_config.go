package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/flipped-aurora/gin-vue-admin/server/config"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
)

func readConfig(filename string) (config.Server, error) {
	var cfg config.Server
	v := viper.New()
	v.SetConfigFile(filename)
	if err := v.ReadInConfig(); err != nil {
		return cfg, err
	}
	if err := v.Unmarshal(&cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func companyOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return "", errors.New("GVA_PUBLIC_URL 必须是 HTTPS origin")
	}
	return u.Scheme + "://" + u.Host, nil
}

func envOr(name, fallback string) string {
	if v, ok := os.LookupEnv(name); ok {
		return v
	}
	return fallback
}

func companyRuntimeConfig(master config.Server) (config.Server, error) {
	origin, err := companyOrigin(os.Getenv("GVA_PUBLIC_URL"))
	if err != nil {
		return master, err
	}
	password := os.Getenv("GVA_POSTGRES_PASSWORD")
	// The existing PostgreSQL connector uses a libpq keyword/value DSN.
	if len(password) < 24 || strings.ContainsAny(password, "\\'") || strings.IndexFunc(password, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) >= 0 {
		return master, errors.New("GVA_POSTGRES_PASSWORD 至少需要 24 个字符，且不能包含空白、引号或反斜杠")
	}
	master.System.DbType = "pgsql"
	master.System.ListenHost = "0.0.0.0"
	master.System.Addr = 8888
	master.System.RouterPrefix = ""
	master.Pgsql = config.Pgsql{GeneralDB: config.GeneralDB{
		Path: "gva-db", Port: "5432", Dbname: "gva", Username: "gva", Password: password,
		Config: "sslmode=disable TimeZone=Asia/Shanghai", MaxIdleConns: 5, MaxOpenConns: 25, LogMode: "error",
	}}
	master.Identity = config.Identity{
		Enabled: true, RequireCompanyAdmission: true, ConsoleMFAACR: os.Getenv("GVA_IDENTITY_CONSOLE_MFA_ACR"),
		Issuer: os.Getenv("KC_ISSUER"), ClientID: envOr("GVA_IDENTITY_CLIENT_ID", "gva-console"),
		ClientSecret:        os.Getenv("GVA_IDENTITY_CLIENT_SECRET"),
		ServiceClientID:     envOr("GVA_IDENTITY_SERVICE_CLIENT_ID", "gva-directory"),
		ServiceClientSecret: os.Getenv("GVA_IDENTITY_SERVICE_CLIENT_SECRET"),
		RedirectURL:         origin + "/api/admin/auth/callback", FrontendURL: origin + "/#/auth/callback", LogoutRedirectURL: origin + "/",
	}
	return master, nil
}

func configKey(encoding *base64.Encoding) (string, error) {
	var data [32]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return encoding.EncodeToString(data[:]), nil
}

func renderCompanyConfig(filename, defaultConfig string) error {
	master, err := readConfig(defaultConfig)
	if err != nil {
		return errors.New("无法读取镜像内致慧配置模板")
	}
	desired, err := companyRuntimeConfig(master)
	if err != nil {
		return err
	}
	if info, err := os.Lstat(filename); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
			return errors.New("现有致慧配置必须为私有普通文件")
		}
		existing, err := readConfig(filename)
		if err != nil {
			return errors.New("无法读取现有致慧私有配置")
		}
		desired.Identity.EncryptionKey = existing.Identity.EncryptionKey
		if err := desired.Identity.Validate(existing.JWT.SigningKey); err != nil {
			return err
		}
		if existing.Identity != desired.Identity || existing.System.DbType != desired.System.DbType ||
			existing.System.RouterPrefix != desired.System.RouterPrefix ||
			existing.Pgsql.Dsn() != desired.Pgsql.Dsn() {
			return errors.New("安装参数与现有致慧配置不一致，请保留原配置并单独进行迁移")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	desired.JWT.SigningKey, err = configKey(base64.RawURLEncoding)
	if err != nil {
		return err
	}
	desired.JWT.Issuer = "gva-company"
	desired.Identity.EncryptionKey, err = configKey(base64.StdEncoding)
	if err != nil {
		return err
	}
	if err := desired.Identity.Validate(desired.JWT.SigningKey); err != nil {
		return err
	}
	payload, err := yaml.Marshal(desired)
	if err != nil {
		return errors.New("生成致慧私有配置失败")
	}
	folder := filepath.Dir(filename)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(folder, ".company-gva-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(payload); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), filename); err != nil {
		return fmt.Errorf("无法创建致慧私有配置: %w", err)
	}
	return nil
}
