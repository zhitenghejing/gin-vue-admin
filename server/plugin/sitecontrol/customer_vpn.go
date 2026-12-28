package sitecontrol

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

var (
	errCustomerVPNConfigured = errors.New("该客户已配置 VPN")
	errCustomerVPNOnline     = errors.New("客户的 VPN 仍在线，请断开并停止客户端后重试")
)

type customerVPNBinding struct {
	TenantID string `json:"tenantId"`
	SiteID   string `json:"siteId"`
	Address  string `json:"address"`
	Status   string `json:"status"`
	static   bool
}

func customerVPNBindings(db *gorm.DB, static map[string]string, tenantID string) ([]customerVPNBinding, error) {
	out := []customerVPNBinding{}
	var sites []Site
	business := db.Select("id", "tenant_id")
	managedQuery := db
	if tenantID != "" {
		business = business.Where("tenant_id = ?", tenantID)
		managedQuery = managedQuery.Where("tenant_id = ?", tenantID)
	}
	if len(static) != 0 {
		if err := business.Find(&sites).Error; err != nil {
			return nil, err
		}
		for _, site := range sites {
			if address := static[site.ID]; address != "" {
				out = append(out, customerVPNBinding{TenantID: site.TenantID, SiteID: site.ID, Address: address, static: true})
			}
		}
	}
	var managed []vpnManagedSite
	if err := managedQuery.Where("tenant_id <> ?", "").Find(&managed).Error; err != nil {
		return nil, err
	}
	for _, site := range managed {
		out = append(out, customerVPNBinding{TenantID: site.TenantID, SiteID: site.ID, Address: site.TunnelAddress})
	}
	return out, nil
}

func (h *vpnHub) sessions(ctx context.Context) ([]vpnHubClient, error) {
	if h == nil {
		return nil, errVPNHubUnavailable
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	m, err := h.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer m.Close()
	return m.clients()
}

func (s Service) customerVPN(ctx context.Context, cfg *vpnConfig, hub *vpnHub) ([]customerVPNBinding, error) {
	var static map[string]string
	if cfg != nil {
		var err error
		static, err = cfg.activeStaticSites()
		if err != nil {
			return nil, err
		}
	}
	bindings, err := customerVPNBindings(s.DB.WithContext(ctx), static, "")
	if err != nil || len(bindings) == 0 {
		return bindings, err
	}
	clients, hubErr := hub.sessions(ctx)
	online := make(map[string]bool, len(clients))
	for _, client := range clients {
		online[client.Name] = true
	}
	for i := range bindings {
		binding := &bindings[i]
		switch {
		case hubErr != nil:
			binding.Status = "unknown"
		case online[binding.SiteID]:
			binding.Status = "online"
		default:
			binding.Status = "offline"
		}
	}
	return bindings, nil
}

func verifyCustomerVPNOffline(ctx context.Context, hub *vpnHub, bindings []customerVPNBinding) error {
	if len(bindings) == 0 {
		return nil
	}
	clients, err := hub.sessions(ctx)
	if err != nil {
		return err
	}
	for _, client := range clients {
		for _, binding := range bindings {
			if client.Name == binding.SiteID {
				return errCustomerVPNOnline
			}
		}
	}
	return nil
}

func (s Service) deleteCustomer(ctx context.Context, cfg *vpnConfig, hub *vpnHub, actor uint, tenantID string) error {
	if !idOK(tenantID) {
		return ErrInvalid
	}
	return s.withOfflineVPN(ctx, cfg, hub, tenantID, "", func(tx *gorm.DB) error {
		grantIDs := tx.Model(&Grant{}).Select("id").Where("tenant_id = ?", tenantID)
		for _, record := range []any{&Launch{}, &LaunchReceipt{}} {
			if err := tx.Where("grant_id IN (?)", grantIDs).Delete(record).Error; err != nil {
				return err
			}
		}
		businessSite := tx.Model(&Site{}).Select("id").Where("tenant_id = ?", tenantID)
		if err := s.queueEmployees(tx, actor, tenantID, ""); err != nil {
			return err
		}
		if err := s.removeSiteCredentials(tx, businessSite, actor); err != nil {
			return err
		}
		people := tx.Model(&Person{}).Select("id").Where("tenant_id = ?", tenantID)
		if err := tx.Where("person_id IN (?)", people).Delete(&customerSiteSession{}).Error; err != nil {
			return err
		}
		for _, record := range []any{&onCallPolicy{}, &testDial{}, &Grant{}, &CustomerAssignment{}, &Invitation{}, &EmployeeOpening{}, &Person{}, &Site{}} {
			if err := tx.Where("tenant_id = ?", tenantID).Delete(record).Error; err != nil {
				return err
			}
		}
		if err := stopOnCall(tx.Where("tenant_id = ?", tenantID)); err != nil {
			return err
		}
		if err := tx.Delete(&Tenant{}, "id = ?", tenantID).Error; err != nil {
			return err
		}
		if err := recordAudit(tx, Audit{ActorID: actor, TenantID: tenantID, Action: "tenant.delete"}); err != nil {
			return err
		}
		return nil
	})
}

// An empty siteID means the whole customer. For a single site, never release
// an independent customer VPN that is not part of its installation.
func (s Service) withOfflineVPN(ctx context.Context, cfg *vpnConfig, hub *vpnHub, tenantID, siteID string, remove func(*gorm.DB) error) error {
	defer cfg.lockManagedSites()()
	var static map[string]string
	if cfg != nil {
		var err error
		static, err = cfg.activeStaticSites()
		if err != nil {
			return err
		}
	}
	var restore []func() error
	var readyToCommit bool
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lock(tx).First(&tenant, "id = ?", tenantID).Error; err != nil {
			return err
		}
		bindings, err := customerVPNBindings(tx, static, tenantID)
		if err != nil {
			return err
		}
		if siteID != "" {
			site, err := siteByID(lock(tx), siteID)
			if err != nil {
				return err
			}
			if site.TenantID != tenantID {
				return ErrDenied
			}
			var install siteInstallation
			if err := lock(tx).Where("site_id = ?", siteID).Limit(1).Find(&install).Error; err != nil {
				return err
			}
			linked := bindings[:0]
			for _, binding := range bindings {
				if binding.SiteID == siteID || binding.SiteID == install.VPNID {
					linked = append(linked, binding)
				}
			}
			bindings = linked
			if install.Address != "" && (len(bindings) != 1 || bindings[0].SiteID != install.VPNID || bindings[0].Address != install.Address) {
				return ErrConflict
			}
		}
		businessSite := tx.Model(&Site{}).Select("id").Where("tenant_id = ?", tenantID)
		if cfg == nil {
			var previouslyConfigured int64
			if err := tx.Model(&vpnEnrollment{}).Where("site_id IN (?)", businessSite).Count(&previouslyConfigured).Error; err != nil {
				return err
			}
			if previouslyConfigured > 0 {
				return errVPNHubUnavailable
			}
		}
		if len(bindings) > 0 && (cfg == nil || cfg.managed == nil) {
			return errVPNHubUnavailable
		}
		if err := verifyCustomerVPNOffline(ctx, hub, bindings); err != nil {
			return err
		}
		for _, binding := range bindings {
			if binding.static {
				recover, err := cfg.managed.disableStatic(binding.SiteID)
				if err != nil {
					return err
				}
				if recover != nil {
					restore = append(restore, recover)
				}
			} else {
				removed, err := cfg.managed.remove(binding.SiteID, binding.Address)
				if err != nil {
					return err
				}
				if removed {
					restore = append(restore, func() error { return cfg.managed.ensure(binding.SiteID, binding.Address) })
				}
			}
			if !binding.static {
				if err := tx.Delete(&vpnManagedSite{}, "id = ? AND tenant_id = ?", binding.SiteID, tenantID).Error; err != nil {
					return err
				}
			}
			if err := tx.Delete(&vpnEnrollment{}, "site_id = ?", binding.SiteID).Error; err != nil {
				return err
			}
			if err := tx.Delete(&alertSourceToken{}, "site_id = ?", binding.SiteID).Error; err != nil {
				return err
			}
		}
		if err := verifyCustomerVPNOffline(ctx, hub, bindings); err != nil {
			return err
		}

		if err := remove(tx); err != nil {
			return err
		}
		readyToCommit = true
		return nil
	})
	if err != nil && !readyToCommit {
		for i := len(restore) - 1; i >= 0; i-- {
			err = errors.Join(err, restore[i]())
		}
	}
	return err
}
