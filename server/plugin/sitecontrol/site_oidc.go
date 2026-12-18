package sitecontrol

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type siteOIDC struct {
	SiteID        string `gorm:"size:36;primaryKey"`
	Origin        string `gorm:"size:255;not null"`
	LANSecret     string `gorm:"type:text"`
	NightSecret   string `gorm:"type:text;not null"`
	GatewaySecret string `gorm:"type:text;not null"`
	Ready         bool   `gorm:"not null"`
}

func (siteOIDC) TableName() string { return "site_control_oidc" }

func (row siteOIDC) nightID() string   { return "n9e-site-" + row.SiteID }
func (row siteOIDC) gatewayID() string { return "gva-site-gateway-" + row.SiteID }

func (a API) siteACR() string {
	if a.portal != nil {
		return a.portal.GatewayACR
	}
	return "mfa"
}

func (a API) ensureSiteOIDC(ctx context.Context, siteID string, actor uint) error {
	s := a.service
	if !idOK(siteID) {
		return ErrInvalid
	}
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		return err
	}
	db := s.DB.WithContext(ctx)
	var row siteOIDC
	var site Site
	var installations int64
	err = db.Transaction(func(tx *gorm.DB) error {
		var err error
		site, err = siteByID(lock(tx), siteID)
		if err != nil {
			return err
		}
		if err = tx.Model(&siteInstallation{}).Where("site_id = ?", siteID).Count(&installations).Error; err != nil {
			return err
		}
		err = tx.First(&row, "site_id = ?", siteID).Error
		if err == nil && row.Origin != site.RemoteOrigin {
			return ErrConflict
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		row = siteOIDC{SiteID: site.ID, Origin: site.RemoteOrigin}
		// Only legacy file-based deployments need a Nightingale client here.
		if installations == 0 {
			row.NightSecret, err = runtime.NewSiteClientSecret(row.nightID())
			if err != nil {
				return err
			}
		}
		row.GatewaySecret, err = runtime.NewSiteClientSecret(row.gatewayID())
		if err != nil {
			return err
		}
		return tx.Create(&row).Error
	})
	if err != nil || row.Ready {
		return err
	}
	if installations == 0 {
		if err = runtime.RegisterSiteClient(ctx, row.nightID(), site.Name+" · 夜莺", []string{row.Origin + "/site/v17/callback"}, row.NightSecret, system.SiteClientOptions{RegistrationSaved: s.registration(site, row.nightID(), row.NightSecret), LoginTheme: system.NightingaleLoginTheme}); err != nil {
			return err
		}
	}
	browserFlow := ""
	if a.portal != nil {
		browserFlow = a.portal.GatewayFlow
	}
	if err = runtime.RegisterSiteClient(ctx, row.gatewayID(), site.Name+" · 远程网关", []string{row.Origin + "/access/callback"}, row.GatewaySecret, system.SiteClientOptions{RegistrationSaved: s.registration(site, row.gatewayID(), row.GatewaySecret), ACR: a.siteACR(), BrowserFlow: browserFlow}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if _, err := siteByID(lock(tx), siteID); err != nil {
			return err
		}
		result := tx.Model(&siteOIDC{}).Where("site_id = ? AND ready = ?", siteID, false).Update("ready", true)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "site.oidc.register", SiteID: siteID})
	})
}

func (a API) provisionSiteOIDC(c *gin.Context) {
	actor, err := a.actor(c, true)
	var input struct {
		SiteID string `json:"siteId"`
	}
	if err == nil {
		err = readJSON(c, &input)
	}
	if err == nil {
		err = a.ensureSiteOIDC(c.Request.Context(), input.SiteID, actor.ID)
	}
	writeResult(c, nil, err)
}

func (a API) downloadSiteOIDC(c *gin.Context) {
	actor, err := a.actor(c, true)
	if err != nil || !idOK(c.Query("siteId")) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	db := a.service.DB.WithContext(c.Request.Context())
	site, err := siteByID(db, c.Query("siteId"))
	var row siteOIDC
	if err != nil || db.First(&row, "site_id = ? AND origin = ? AND ready = ?", site.ID, site.RemoteOrigin, true).Error != nil || row.LANSecret != "" || row.NightSecret == "" {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	night, err := runtime.OpenSiteClientSecret(row.nightID(), row.NightSecret)
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	gateway, err := runtime.OpenSiteClientSecret(row.gatewayID(), row.GatewaySecret)
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	data, err := zipSiteOIDC(site, row, a.service.Issuer, night, gateway, a.siteACR())
	if err != nil || recordAudit(db, Audit{ActorID: actor.ID, Action: "site.oidc.download", SiteID: site.ID}) != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Disposition", `attachment; filename="nightingale-oidc-`+site.ID+`.zip"`)
	c.Data(http.StatusOK, "application/zip", data)
}

func zipSiteOIDC(site Site, row siteOIDC, issuer, night, gateway, acr string) ([]byte, error) {
	quote := strconv.Quote
	nightingale := fmt.Sprintf("[Center.SiteAccess]\nSiteID = %s\nTenantID = %s\nRemoteOrigin = %s\nIssuer = %s\nClientID = %s\nOIDCSecretFile = %s\n",
		quote(site.ID), quote(site.TenantID), quote(site.RemoteOrigin), quote(issuer), quote(row.nightID()), quote("/etc/nightingale/site-oidc.secret"))
	gatewayConfig, err := json.MarshalIndent(struct {
		SiteID       string `json:"siteId"`
		Origin       string `json:"origin"`
		Issuer       string `json:"issuer"`
		ClientID     string `json:"clientId"`
		ClientSecret string `json:"clientSecret"`
		RequiredACR  string `json:"requiredACR"`
		MaxMFAAge    int    `json:"maxMFAAgeSeconds"`
	}{site.ID, site.RemoteOrigin, issuer, row.gatewayID(), gateway, acr, int(customerAuthAge.Seconds())}, "", "  ")
	if err != nil {
		return nil, err
	}
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, item := range []struct{ name, contents string }{
		{"site-oidc.toml", nightingale}, {"site-oidc.secret", night + "\n"}, {"gateway-oidc.json", string(gatewayConfig) + "\n"},
	} {
		header := &zip.FileHeader{Name: item.name, Method: zip.Deflate}
		header.SetMode(0600)
		output, err := writer.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		if _, err := output.Write([]byte(item.contents)); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
