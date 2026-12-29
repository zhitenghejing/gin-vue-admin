package sitecontrol

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	errSiteRemote           = errors.New("远程网关地址需要 HTTPS。院内 HTTP 服务请使用自动接入，填写院内夜莺地址")
	errSiteLAN              = errors.New("院内夜莺地址须为 HTTP 或 HTTPS 私网 IPv4 地址，可带端口，不含路径、用户名或参数")
	errSitePool             = errors.New("没有可分配的 VPN 地址，请检查服务器地址池")
	errSiteEnrollmentOrigin = errors.New("请检查中控的 HTTPS 登录回调地址，系统无法生成站点接入码")
	errAutoDisabled         = errors.New("自动接入不可用，请检查中控的站点接入配置")
)

type siteAutomation struct {
	vpn              *vpnConfig
	domain           string
	issuer           *siteCertificateIssuer
	controlOrigin    string
	enrollmentOrigin string
	settings         automationConfig
	dial             func(context.Context, string, string) (net.Conn, error)
}

// A VPN enrollment and a business site have independent IDs. Pin the mapping
// under the tenant lock before accepting any enrollment credentials.
type siteInstallation struct {
	SiteID          string `gorm:"size:36;primaryKey"`
	VPNID           string `gorm:"size:36;not null;uniqueIndex"`
	Address         string `gorm:"size:15;not null"`
	LocalOrigin     string `gorm:"size:255;not null"`
	ExpiresAt       time.Time
	RootExpiresAt   time.Time
	RootFingerprint string `gorm:"size:64"`
	KeyHash         string `gorm:"size:64" json:"-"`
	Sealed          string `gorm:"type:text" json:"-"`
}

func (siteInstallation) TableName() string { return "site_control_installations" }

func (row siteInstallation) describe(site *Site) {
	site.AutoConnect = true
	site.LocalOrigin = row.LocalOrigin
	if row.Address != "" {
		site.VPNSiteID = row.VPNID
	}
	site.TunnelAddress = row.Address
	if row.ExpiresAt.IsZero() {
		site.AgentFingerprint, site.GatewayFingerprint = "", ""
	} else {
		site.AccessExpiresAt = &row.ExpiresAt
		site.IngressCAExpiresAt = &row.RootExpiresAt
	}
}

// This is the hospital's browser entry, never a destination dialled by GVA.
func lanOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" || strings.HasSuffix(u.Host, ":") ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" || strings.ContainsAny(raw, "?#%") {
		return "", errSiteLAN
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return "", errSiteLAN
	}
	if p := u.Port(); p != "" {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 || p != strconv.FormatUint(n, 10) {
			return "", errSiteLAN
		}
	}
	return u.Scheme + "://" + u.Host, nil
}

func (a *siteAutomation) vpnForCustomer(tx *gorm.DB, actor uint, tenant Tenant) (customerVPNBinding, error) {
	cfg := a.vpn
	static, err := cfg.activeStaticSites()
	if err != nil {
		return customerVPNBinding{}, err
	}
	bound, err := customerVPNBindings(tx, static, tenant.ID)
	if err != nil {
		return customerVPNBinding{}, err
	}
	if len(bound) > 1 {
		return customerVPNBinding{}, ErrConflict
	}
	if len(bound) == 1 {
		return bound[0], nil
	}
	m := cfg.managed
	if m == nil {
		return customerVPNBinding{}, errSitePool
	}
	var addresses []string
	if err = tx.Model(&vpnManagedSite{}).Pluck("tunnel_address", &addresses).Error; err != nil {
		return customerVPNBinding{}, err
	}
	used := make(map[string]bool, len(static)+len(addresses))
	for _, address := range static {
		used[address] = true
	}
	for _, address := range addresses {
		used[address] = true
	}
	prefix := m.subnet
	if m.pool.IsValid() {
		prefix = m.pool
	}
	id := uuid.NewString()
	for addr := prefix.Addr(); prefix.Contains(addr); addr = addr.Next() {
		if !m.canAllocate(addr) || used[addr.String()] {
			continue
		}
		if err = m.checkAvailable(id, addr.String()); errors.Is(err, errVPNAddressInUse) {
			continue
		} else if err != nil {
			return customerVPNBinding{}, err
		}
		site := vpnManagedSite{ID: id, TenantID: tenant.ID, Name: tenant.Name, TunnelAddress: addr.String()}
		if err = tx.Create(&site).Error; err != nil {
			return customerVPNBinding{}, err
		}
		return customerVPNBinding{SiteID: id, TenantID: tenant.ID, Address: site.TunnelAddress}, recordAudit(tx, Audit{Action: "vpn.hub.site.create", ActorID: actor, TenantID: tenant.ID, SiteID: id})
	}
	return customerVPNBinding{}, errSitePool
}

func validBrowserSites(sites map[string]browserSite) bool {
	used := make(map[string]bool)
	for id, entry := range sites {
		label := entry.Label
		if !idOK(id) || strings.ToLower(id) != id || len(label) > 36 || !vpnHostValid(label) || strings.Contains(label, ".") || strings.HasPrefix(label, "n9e-") || strings.ToLower(label) != label || used[label] {
			return false
		}
		used[label] = true
	}
	return true
}

func (a *siteAutomation) browserOrigin(site Site) string {
	if a != nil {
		if entry, ok := a.settings.BrowserSites[site.ID]; ok && site.RemoteOrigin == "https://"+a.gatewayHost(site.ID) {
			return "https://" + a.hostForLabel(entry.Label)
		}
	}
	return site.RemoteOrigin
}

func (a *siteAutomation) gatewayHost(id string) string {
	return a.hostForLabel("n9e-" + strings.ReplaceAll(id, "-", ""))
}

func (a *siteAutomation) hostForLabel(label string) string {
	host := label + "." + a.domain
	if port := a.settings.PublicPort; port != 0 && port != 443 {
		return net.JoinHostPort(host, strconv.Itoa(int(port)))
	}
	return host
}

func (s Service) createAutomaticSite(ctx context.Context, actor uint, input SiteInput) (Site, error) {
	a := s.automation
	if a == nil || a.vpn == nil || a.domain == "" {
		return Site{}, errAutoDisabled
	}
	if a.enrollmentOrigin == "" {
		return Site{}, errSiteEnrollmentOrigin
	}
	local, err := lanOrigin(input.LocalOrigin)
	if err != nil {
		return Site{}, err
	}
	if input.RemoteOrigin != "" || input.AgentFingerprint != "" || input.GatewayFingerprint != "" || len(input.ApprovedGroupIDs) != 0 {
		return Site{}, ErrInvalid
	}
	defer a.vpn.lockManagedSites()()
	id := uuid.NewString()
	// Non-hex sentinels satisfy existing NOT NULL/unique columns. No
	// MachineIdentity exists for an unpaired site.
	site := Site{ID: id, TenantID: input.TenantID, Name: input.Name, Consent: input.Consent, Version: 1,
		RemoteOrigin:     "https://" + a.gatewayHost(id),
		AgentFingerprint: "pending-agent-" + id, GatewayFingerprint: "pending-gateway-" + id,
		MobileEnabled: input.MobileEnabled, NotifyEnabled: input.NotifyEnabled}
	var install siteInstallation
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lock(tx).First(&tenant, "id = ?", site.TenantID).Error; err != nil {
			return err
		}
		var total int64
		if err := tx.Model(&Site{}).Where("tenant_id = ?", tenant.ID).Count(&total).Error; err != nil {
			return err
		}
		if total != 0 {
			return ErrConflict
		}
		binding, err := a.vpnForCustomer(tx, actor, tenant)
		if err != nil {
			return err
		}
		install = siteInstallation{SiteID: id, VPNID: binding.SiteID, Address: binding.Address, LocalOrigin: local}
		if err = tx.Create(&site).Error; err != nil {
			return err
		}
		if err = tx.Create(&install).Error; err != nil {
			return err
		}
		// A previously issued VPN-only code cannot be upgraded into a credential
		// for the new business site.
		if err = tx.Model(&vpnEnrollment{}).Where("site_id = ?", binding.SiteID).Updates(map[string]any{"code_digest": binding.SiteID, "code_expires_at": time.Now().UTC()}).Error; err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "site.save", TenantID: tenant.ID, SiteID: id})
	})
	if err != nil {
		return Site{}, err
	}
	install.describe(&site)
	return site, nil
}
