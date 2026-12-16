package sitecontrol

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Only an explicit admin export registers Nightingale login. LAN, remote and gateway
// clients have distinct audiences, credentials and redirects.
type nativeOIDCClient struct {
	SiteID       string `gorm:"size:36;primaryKey"`
	Origin       string `gorm:"size:255;primaryKey"`
	RemoteOrigin string `gorm:"size:255"`
	LoginTheme   string `gorm:"size:64"`
	RemoteSecret string `gorm:"type:text" json:"-"`
	Secret       string `gorm:"type:text;not null" json:"-"`
	Ready        bool   `gorm:"not null"`
}

func (nativeOIDCClient) TableName() string { return "site_control_native_oidc" }

func (row nativeOIDCClient) clientID() string {
	binding := row.Origin + "\x00" + row.RemoteOrigin
	if row.LoginTheme != "" {
		binding += "\x00" + row.LoginTheme
	}
	digest := sha256.Sum256([]byte(binding))
	return fmt.Sprintf("n9e-lan-%s-%x", row.SiteID, digest[:8])
}

func (row nativeOIDCClient) remoteClientID() string {
	return "n9e-remote-" + strings.TrimPrefix(row.clientID(), "n9e-lan-")
}

type nativeOIDCConfig struct {
	TOML string `json:"toml"`
}

func (a API) nativeOIDC(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input struct {
		SiteID      string `json:"siteId"`
		LocalOrigin string `json:"localOrigin"`
	}
	if err == nil {
		err = readJSON(c, &input)
	}
	var result nativeOIDCConfig
	if err == nil {
		result.TOML, err = a.service.nativeOIDCTOML(c.Request.Context(), input.SiteID, input.LocalOrigin, actor.ID)
	}
	writeResult(c, result, err)
}

func (s Service) nativeOIDCTOML(ctx context.Context, id, expectedOrigin string, actor uint) (string, error) {
	if !idOK(id) || s.automation == nil {
		return "", ErrInvalid
	}
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		return "", err
	}
	db := s.DB.WithContext(ctx)
	var row nativeOIDCClient
	var site Site
	// Persist the sealed secret before registration so a timeout is retryable.
	err = db.Transaction(func(tx *gorm.DB) error {
		var err error
		site, err = siteByID(lock(tx), id)
		if err != nil {
			return err
		}
		var install siteInstallation
		if err := tx.First(&install, "site_id = ?", id).Error; err != nil {
			return err
		}
		origin, err := lanOrigin(install.LocalOrigin)
		if err != nil || origin != install.LocalOrigin {
			return errSiteLAN
		}
		if origin != expectedOrigin {
			return ErrConflict
		}
		err = tx.First(&row, "site_id = ? AND origin = ?", id, origin).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil && row.RemoteOrigin == site.RemoteOrigin && row.LoginTheme == system.NightingaleLoginTheme && row.RemoteSecret != "" {
			return nil
		}
		if err == nil {
			if err := s.rememberNative(tx, site, row); err != nil {
				return err
			}
		}
		// Older clients may lack the remote callback or the branded login theme.
		// Register a distinct successor only on explicit export. Do not change
		// any existing Keycloak client or already-installed login.
		row = nativeOIDCClient{SiteID: id, Origin: origin, RemoteOrigin: site.RemoteOrigin, LoginTheme: system.NightingaleLoginTheme}
		row.Secret, err = runtime.NewSiteClientSecret(row.clientID())
		if err != nil {
			return err
		}
		row.RemoteSecret, err = runtime.NewSiteClientSecret(row.remoteClientID())
		if err != nil {
			return err
		}
		return tx.Save(&row).Error
	})
	if err != nil {
		return "", err
	}
	backchannel := s.automation.settings.OIDCLoopbackByOrigin[row.Origin]
	if backchannel != "" {
		host, ok := strings.CutPrefix(backchannel, "http://")
		address, err := netip.ParseAddrPort(host)
		if !ok || err != nil || !address.Addr().IsLoopback() || address.Port() == 0 || address.String() != host {
			return "", ErrInvalid
		}
	}
	callback := row.Origin + "/callback"
	if !row.Ready {
		if err := runtime.RegisterSiteClient(ctx, row.clientID(), site.Name+" · 夜莺院内登录", []string{callback}, row.Secret, system.SiteClientOptions{RegistrationSaved: s.registration(site, row.clientID(), row.Secret), LoginTheme: row.LoginTheme}); err != nil {
			return "", err
		}
		if err := runtime.RegisterSiteClient(ctx, row.remoteClientID(), site.Name+" · 夜莺远程登录", []string{row.RemoteOrigin + "/site/v17/callback"}, row.RemoteSecret, system.SiteClientOptions{RegistrationSaved: s.registration(site, row.remoteClientID(), row.RemoteSecret), LoginTheme: row.LoginTheme}); err != nil {
			return "", err
		}
	}
	remoteSecret, err := runtime.OpenSiteClientSecret(row.remoteClientID(), row.RemoteSecret)
	if err != nil {
		return "", err
	}
	secret, err := runtime.OpenSiteClientSecret(row.clientID(), row.Secret)
	if err != nil {
		return "", err
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		if _, err := siteByID(lock(tx), id); err != nil {
			return err
		}
		var install siteInstallation
		if err := tx.First(&install, "site_id = ?", id).Error; err != nil {
			return err
		}
		if install.LocalOrigin != row.Origin {
			return ErrConflict
		}
		if !row.Ready {
			result := tx.Model(&row).Where("login_theme = ? AND secret = ? AND remote_secret = ?", row.LoginTheme, row.Secret, row.RemoteSecret).Update("ready", true)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return ErrConflict
			}
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "site.oidc.native.export", SiteID: id, TenantID: site.TenantID})
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(`Enable = true
DisplayName = "使用 Keycloak 登录"
RedirectURL = %q
SsoAddr = %q
SsoLogoutAddr = ""
ClientId = %q
ClientSecret = %q
RemoteClientId = %q
RemoteClientSecret = %q
ProxyURL = ""
SkipTlsVerify = false
CoverAttributes = false
DefaultRoles = ['Guest']
DefaultTeams = []
Scopes = ['openid', 'profile', 'email']
BackchannelURL = %q
[Attributes]
Username = 'sub'
Nickname = 'preferred_username'
Email = 'email'
`, callback, s.Issuer, row.clientID(), secret, row.remoteClientID(), remoteSecret, backchannel), nil
}
