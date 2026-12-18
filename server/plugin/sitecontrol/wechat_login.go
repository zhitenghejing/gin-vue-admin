package sitecontrol

import (
	"context"
	"os"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"gorm.io/gorm/clause"
)

type wechatLoginClient struct {
	ID         string `gorm:"primaryKey;size:64"`
	Credential string `gorm:"type:text;not null" json:"-"`
	Ready      bool
}

func (wechatLoginClient) TableName() string { return "site_wechat_oidc_clients" }

type WechatIdentity struct {
	ClientID     string
	ClientSecret string `json:"-"`
	RequiredACR  string
}

// WechatOrigin is shared by the mini program, official accounts and OIDC registration.
func WechatOrigin() string {
	return configuredOrigin("GVA_SITE_WECHAT_ORIGIN", enrollmentOrigin(global.GVA_CONFIG.Identity.RedirectURL))
}

// Only an administrator enabling a channel may register the dedicated client.
// Save its sealed credential before contacting Keycloak so retries reuse it.
func (s Service) WechatLogin(ctx context.Context, provision bool) (WechatIdentity, error) {
	var login WechatIdentity
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		return login, err
	}
	origin := WechatOrigin()
	if origin == "" {
		return login, ErrUnavailable
	}
	callback := origin + "/api/site-wechat/bind/callback"
	gatewayACR, gatewayFlow := "mfa", ""
	portal, err := loadCustomerPortal(os.Getenv("GVA_SITE_CUSTOMER_OIDC_CONFIG"), "/site-control/customer")
	if err != nil {
		return login, err
	}
	if portal != nil {
		gatewayACR, gatewayFlow = portal.GatewayACR, portal.GatewayFlow
	}
	// Preserve the original registration key when an existing installation
	// switches the same Keycloak client to the console login flow.
	login.ClientID = "gva-wechat-" + credentialDigest(callback + "|" + gatewayACR + "|" + gatewayFlow)[:24]
	options := system.SiteClientOptions{ACR: gatewayACR, BrowserFlow: gatewayFlow, LoginTheme: "gva-console"}
	if portal != nil && portal.ConsolePasswordFlowID != "" {
		options.ACR, options.BrowserFlow = portal.loginACR, portal.ConsolePasswordFlowID
		options.PasswordOnly = true
	}
	login.RequiredACR = options.ACR
	db := s.DB.WithContext(ctx)
	var row wechatLoginClient
	if err = db.Where("id = ?", login.ClientID).Limit(1).Find(&row).Error; err != nil {
		return login, err
	}
	if !row.Ready && !provision {
		return login, ErrUnavailable
	}
	if row.ID == "" {
		row.ID = login.ClientID
		row.Credential, err = runtime.NewSiteClientSecret(row.ID)
		if err != nil {
			return login, err
		}
		if err = db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
			return login, err
		}
		if err = db.First(&row, "id = ?", login.ClientID).Error; err != nil {
			return login, err
		}
	}
	if !row.Ready {
		if err = runtime.RegisterSiteClient(ctx, row.ID, "致慧微信绑定", []string{callback}, row.Credential, options); err != nil {
			return login, err
		}
		if err = db.Model(&row).Update("ready", true).Error; err != nil {
			return login, err
		}
	}
	login.ClientSecret, err = runtime.OpenSiteClientSecret(row.ID, row.Credential)
	return login, err
}
