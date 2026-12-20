package sitecontrol

import (
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"gorm.io/gorm"
)

type siteAccessProfile struct {
	VPNSubnet      string    `json:"vpnSubnet,omitempty"`
	ControlTarget  string    `json:"controlTarget,omitempty"`
	IssuerTarget   string    `json:"issuerTarget,omitempty"`
	Version        int       `json:"version"`
	SiteID         string    `json:"siteId"`
	TenantID       string    `json:"tenantId"`
	SiteName       string    `json:"siteName"`
	LocalOrigin    string    `json:"localOrigin"`
	RemoteOrigin   string    `json:"remoteOrigin"`
	ControlOrigin  string    `json:"controlOrigin"`
	ControlCAPEM   string    `json:"controlCaPem"`
	AgentCertPEM   string    `json:"agentCertPem"`
	IngressCAPEM   string    `json:"ingressCaPem"`
	IngressCertPEM string    `json:"ingressCertPem"`
	Issuer         string    `json:"issuer"`
	MobileKey      string    `json:"mobileKey"`
	NotifyKey      string    `json:"notifyKey"`
	GatewayKey     string    `json:"gatewayKey"`
	ExpiresAt      time.Time `json:"expiresAt"`
}

func (row siteInstallation) binding() string {
	return row.SiteID + "/" + row.VPNID + "/" + row.KeyHash
}

func (s Service) installation(tx *gorm.DB, vpnID, address, tenantID string) (siteInstallation, Site, error) {
	var row siteInstallation
	var site Site
	// Follow the same lock order as site edits (business site, installation).
	if err := tx.Select("site_id").Where("vpn_id = ?", vpnID).Limit(1).Find(&row).Error; err != nil || row.SiteID == "" {
		return row, site, err
	}
	site, err := siteByID(lock(tx), row.SiteID)
	if err != nil {
		return row, site, err
	}
	if err = lock(tx).First(&row, "vpn_id = ?", vpnID).Error; err != nil {
		return row, site, err
	}
	if row.Address != address || row.SiteID != site.ID || site.TenantID != tenantID {
		return row, site, ErrDenied
	}
	return row, site, nil
}

// attachSiteAccess executes inside the VPN token transaction. Any invalid CSR,
// failed decryption or failed write rolls back the entire redemption.
func (s Service) attachSiteAccess(tx *gorm.DB, out *vpnProfile, tenantID, vpnHash string, requests []InstallationCSRs, renewal bool, now time.Time) error {
	row, site, err := s.installation(tx, out.SiteID, out.TunnelAddress, tenantID)
	if row.SiteID != "" && renewal && row.KeyHash == "" && err == nil {
		// A previous VPN-only installation may keep its tunnel. Its renewal
		// token is never sufficient to pick up business credentials.
		return nil
	}
	if err != nil || row.SiteID == "" {
		return err
	}
	a := s.automation
	if a == nil || !a.issuer.available() || a.controlOrigin == "" {
		return errAutoDisabled
	}
	if len(requests) != 1 {
		return ErrInvalid
	}
	keys, err := requests[0].keys(site.ID, vpnHash)
	if err != nil {
		return err
	}
	replace := row.KeyHash != "" && row.KeyHash != keys.hash
	if renewal && replace {
		return ErrDenied
	}

	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		return err
	}
	var material gatewayMaterial
	if row.KeyHash != "" && !replace {
		if err = runtime.OpenSiteGateway(row.binding(), row.Sealed, &material); err != nil {
			return err
		}
	}
	if !renewal || row.ExpiresAt.Sub(now) <= vpnRenewWindow || !a.issuer.signedByCurrentCA(material.AgentCert) {
		row.KeyHash = keys.hash
		row.ExpiresAt = out.ExpiresAt.UTC().Truncate(time.Second)
		if a.issuer.ca.NotAfter.Before(row.ExpiresAt) {
			row.ExpiresAt = a.issuer.ca.NotAfter
		}
		material, err = a.issuer.issueAccess(&site, &row, keys, now, material, renewal)
		if err != nil {
			return err
		}
		row.Sealed, err = runtime.SealSiteGateway(row.binding(), material)
		if err != nil {
			return err
		}
		if err = storeMachineRotation(tx, row, site, renewal, replace); err != nil {
			return err
		}
	}
	subnet, control, issuer := a.bridgeTargets()
	out.SiteAccess = &siteAccessProfile{VPNSubnet: subnet, ControlTarget: control, IssuerTarget: issuer,
		Version: 1, SiteID: site.ID, TenantID: site.TenantID, SiteName: site.Name, LocalOrigin: row.LocalOrigin,
		RemoteOrigin: site.RemoteOrigin, ControlOrigin: a.controlOrigin, ControlCAPEM: certPEM(a.issuer.ca.Raw),
		AgentCertPEM: material.AgentCert, IngressCAPEM: material.IngressCA, IngressCertPEM: material.IngressCert,
		Issuer:     s.Issuer, // Identity namespace for authorization snapshots, never a login configuration.
		GatewayKey: material.SigningKey, MobileKey: material.MobileKey, NotifyKey: material.NotifyKey, ExpiresAt: row.ExpiresAt.UTC()}
	return nil
}

func storeMachineRotation(tx *gorm.DB, row siteInstallation, site Site, renewal, replace bool) error {
	action := "site.pair"
	updates := map[string]any{"agent_fingerprint": site.AgentFingerprint, "gateway_fingerprint": site.GatewayFingerprint}
	if renewal {
		action = "site.renew"
	}
	if replace {
		action = "site.replace"
		if err := resetAccess(tx, site, 0, updates); err != nil {
			return err
		}
	}
	if err := tx.Model(&site).Updates(updates).Error; err != nil {
		return err
	}
	if err := tx.Where("site_id = ?", site.ID).Delete(&MachineIdentity{}).Error; err != nil {
		return err
	}
	ids := []MachineIdentity{{Fingerprint: site.AgentFingerprint, SiteID: site.ID, Kind: "agent"}, {Fingerprint: site.GatewayFingerprint, SiteID: site.ID, Kind: "gateway"}}
	if err := tx.Create(&ids).Error; err != nil {
		return err
	}
	if err := tx.Save(&row).Error; err != nil {
		return err
	}
	return recordAudit(tx, Audit{Action: action, SiteID: site.ID, TenantID: site.TenantID})
}

func resetAccess(tx *gorm.DB, site Site, actor uint, updates map[string]any) error {
	if err := revokeGrants(tx, actor, "site_id = ?", site.ID); err != nil {
		return err
	}
	updates["version"] = site.Version + 1
	updates["ready_version"] = 0
	updates["ready_grant_ids"] = nil
	updates["healthy"] = false
	updates["gateway_healthy"] = false
	updates["group_ids"] = nil
	// Keep the old selection for comparison, but never authorize the new device
	// from a selection made for the previous installation.
	updates["scope_review_required"] = true
	updates["failed_person_ids"] = nil
	updates["employee_session_revocation"] = false
	updates["local_web_scope"] = false
	updates["gateway_local_web_scope"] = false
	return nil
}

// Keep the business record and OIDC redirects but discard all machine
// identities and grants when the administrator removes its VPN binding.
func disconnectInstallation(tx *gorm.DB, vpnID string, actor uint) error {
	var row siteInstallation
	if err := tx.Select("site_id").Where("vpn_id = ?", vpnID).Limit(1).Find(&row).Error; err != nil || row.SiteID == "" {
		return err
	}
	site, err := siteByID(lock(tx), row.SiteID)
	if err != nil {
		return err
	}
	if err = lock(tx).First(&row, "vpn_id = ?", vpnID).Error; err != nil {
		return err
	}
	updates := map[string]any{"agent_fingerprint": "pending-agent-" + site.ID, "gateway_fingerprint": "pending-gateway-" + site.ID}
	if err = resetAccess(tx, site, actor, updates); err != nil {
		return err
	}
	if err = tx.Model(&site).Updates(updates).Error; err != nil {
		return err
	}
	if err = tx.Where("site_id = ?", site.ID).Delete(&MachineIdentity{}).Error; err != nil {
		return err
	}
	// Preserve the link for pre-upgrade events keyed by the retiring VPN ID.
	if err := tx.Model(&alertMessage{}).Where("tenant_id = ? AND site_id = ?", site.TenantID, vpnID).
		Update("linked_site_id", site.ID).Error; err != nil {
		return err
	}
	// The detached marker cannot be a VPN UUID, and stays unique on all DBs.
	row.VPNID = "off-" + strings.ReplaceAll(site.ID, "-", "")
	row.Address, row.KeyHash, row.Sealed, row.ExpiresAt = "", "", "", time.Time{}
	row.RootFingerprint, row.RootExpiresAt = "", time.Time{}
	if err = tx.Save(&row).Error; err != nil {
		return err
	}
	return recordAudit(tx, Audit{Action: "site.unpair", ActorID: actor, SiteID: site.ID, TenantID: site.TenantID})
}

func reconnectInstallation(tx *gorm.DB, vpn vpnManagedSite) error {
	var site Site
	if err := lock(tx).Select("id").Where("tenant_id = ?", vpn.TenantID).Limit(1).Find(&site).Error; err != nil || site.ID == "" {
		return err
	}
	var row siteInstallation
	if err := lock(tx).Where("site_id = ?", site.ID).Limit(1).Find(&row).Error; err != nil || row.SiteID == "" {
		return err
	}
	if row.Address != "" || row.KeyHash != "" || row.Sealed != "" {
		return ErrConflict
	}
	// Keep the existing key until it is rotated or the new VPN is removed.
	if err := tx.Model(&alertSourceToken{}).Where("site_id = ? AND direct = ?", site.ID, true).
		Updates(map[string]any{"site_id": vpn.ID, "direct": false}).Error; err != nil {
		return err
	}
	return tx.Model(&row).Updates(map[string]any{"vpn_id": vpn.ID, "address": vpn.TunnelAddress}).Error
}
