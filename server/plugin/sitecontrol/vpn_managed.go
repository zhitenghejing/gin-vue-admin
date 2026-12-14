package sitecontrol

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	managedCCDHeader  = "# gva-managed-vpn-site\n"
	disabledStaticCCD = "# gva-disabled-static-vpn-site\ndisable\n"
)

var (
	errVPNTunnelAddress = errors.New("隧道地址须在可分配范围内，并避开网络地址、服务端地址及广播地址")
	errVPNAddressInUse  = errors.New("该隧道地址已分配给其他 VPN 站点")
)

type vpnManagedSite struct {
	ID            string `json:"id" gorm:"size:36;primaryKey"`
	Name          string `json:"name" gorm:"size:255;not null"`
	TenantID      string `json:"tenantId,omitempty" gorm:"size:36;index"`
	TunnelAddress string `json:"tunnelAddress" gorm:"size:15;not null;uniqueIndex"`
	Notes         string `json:"notes" gorm:"size:500"`
}

func (vpnManagedSite) TableName() string { return "site_control_vpn_managed_sites" }

type vpnManagedSiteRequest struct {
	TenantID      string `json:"tenantId"`
	TunnelAddress string `json:"tunnelAddress"`
	Notes         string `json:"notes"`
}

type vpnManagedCCD struct {
	mu     sync.Mutex
	dir    string
	subnet netip.Prefix
	pool   netip.Prefix
}

// Mutations of a managed hub share one writer with its enrollment handlers.
func (c *vpnConfig) lockManagedSites() func() {
	if c == nil || c.managed == nil {
		return func() {}
	}
	c.managed.mu.Lock()
	return c.managed.mu.Unlock
}

func (m *vpnManagedCCD) usable(ip netip.Addr) bool {
	if !ip.Is4() || !m.subnet.Contains(ip) || ip == m.subnet.Addr() || ip == m.subnet.Addr().Next() {
		return false
	}
	address := ip.As4()
	hostMask := ^uint32(0) >> m.subnet.Bits()
	return binary.BigEndian.Uint32(address[:])&hostMask != hostMask
}

func (m *vpnManagedCCD) canAllocate(ip netip.Addr) bool {
	return m.usable(ip) && (!m.pool.IsValid() || m.pool.Contains(ip))
}

func (m *vpnManagedCCD) checkAvailable(id, address string) error {
	if !m.pool.IsValid() {
		return nil
	}
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == id || !idOK(entry.Name()) {
			continue
		}
		if !entry.Type().IsRegular() {
			return errVPNHubUnavailable
		}
		profile, err := os.ReadFile(filepath.Join(m.dir, entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for line := range strings.SplitSeq(string(profile), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[0] == "ifconfig-push" && fields[1] == address {
				return errVPNAddressInUse
			}
		}
	}
	return nil
}

func (c *vpnConfig) address(db *gorm.DB, id string) (address string, managed bool, err error) {
	if c == nil {
		return "", false, nil
	}
	if address := c.Sites[id]; address != "" {
		if c.managed != nil {
			disabled, err := c.managed.isStaticDisabled(id)
			if err != nil || disabled {
				return "", false, err
			}
		}
		return address, false, nil
	}
	if c.managed == nil {
		return "", false, nil
	}
	var site vpnManagedSite
	err = db.First(&site, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	return site.TunnelAddress, err == nil, err
}

func (s Service) createVPNManagedSite(ctx context.Context, cfg *vpnConfig, actor uint, input vpnManagedSiteRequest) (vpnManagedSite, error) {
	if cfg == nil || cfg.managed == nil {
		return vpnManagedSite{}, ErrUnavailable
	}
	defer cfg.lockManagedSites()()
	input.Notes = strings.TrimSpace(input.Notes)
	if !idOK(input.TenantID) || utf8.RuneCountInString(input.Notes) > 500 {
		return vpnManagedSite{}, ErrInvalid
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(input.TunnelAddress))
	if err != nil || !cfg.managed.canAllocate(ip) {
		return vpnManagedSite{}, errVPNTunnelAddress
	}
	site := vpnManagedSite{ID: uuid.NewString(), TenantID: input.TenantID, TunnelAddress: ip.String(), Notes: input.Notes}
	if err := cfg.managed.checkAvailable(site.ID, site.TunnelAddress); err != nil {
		return vpnManagedSite{}, err
	}
	staticSites, err := cfg.activeStaticSites()
	if err != nil {
		return vpnManagedSite{}, err
	}
	for _, assigned := range staticSites {
		if assigned == site.TunnelAddress {
			return vpnManagedSite{}, errVPNAddressInUse
		}
	}
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lock(tx).First(&tenant, "id = ?", input.TenantID).Error; err != nil {
			return err
		}
		bindings, err := customerVPNBindings(tx, staticSites, input.TenantID)
		if err != nil {
			return err
		}
		if len(bindings) > 0 {
			return errCustomerVPNConfigured
		}
		site.Name = tenant.Name
		created := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&site)
		if created.Error != nil {
			return created.Error
		}
		if created.RowsAffected != 1 {
			return errVPNAddressInUse
		}
		if err := reconnectInstallation(tx, site); err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, TenantID: site.TenantID, SiteID: site.ID, Action: "vpn.hub.site.create"})
	})
	return site, err
}

func (c *vpnConfig) activeStaticSites() (map[string]string, error) {
	active := maps.Clone(c.Sites)
	if c.managed != nil {
		for id := range active {
			disabled, err := c.managed.isStaticDisabled(id)
			if err != nil {
				return nil, err
			}
			if disabled {
				delete(active, id)
			}
		}
	}
	return active, nil
}

func (m *vpnManagedCCD) isStaticDisabled(id string) (bool, error) {
	data, err := os.ReadFile(filepath.Join(m.dir, id))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return string(data) == disabledStaticCCD, err
}

func (m *vpnManagedCCD) profile(id, address string) (string, []byte, error) {
	ip, err := netip.ParseAddr(address)
	if !idOK(id) || err != nil || !m.usable(ip) {
		return "", nil, ErrUnavailable
	}
	mask := net.IP(net.CIDRMask(m.subnet.Bits(), 32)).String()
	data := []byte(fmt.Sprintf("%sifconfig-push %s %s\n", managedCCDHeader, ip, mask))
	return filepath.Join(m.dir, id), data, nil
}

func (m *vpnManagedCCD) ensure(id, address string) error {
	if ip, err := netip.ParseAddr(address); err != nil || !m.canAllocate(ip) {
		return errVPNTunnelAddress
	}
	path, data, err := m.profile(id, address)
	if err != nil {
		return err
	}
	if err := m.checkAvailable(id, address); err != nil {
		return err
	}
	existing, err := os.ReadFile(path)
	if err == nil {
		if !bytes.Equal(existing, data) {
			return ErrConflict
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := m.write(path, data, false); errors.Is(err, os.ErrExist) {
		// Another code request may have provisioned the same site meanwhile.
		if existing, readErr := os.ReadFile(path); readErr == nil && bytes.Equal(existing, data) {
			return nil
		}
		return ErrConflict
	} else {
		return err
	}
}

func (m *vpnManagedCCD) write(path string, data []byte, replace bool) error {
	// OpenVPN looks up the exact certificate name. The renderer skips staging files.
	temp, err := os.CreateTemp(m.dir, ".gva-managed-ccd-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if err = temp.Chmod(0640); err == nil {
		_, err = temp.Write(data)
	}
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if replace {
		return os.Rename(temp.Name(), path)
	}
	return os.Link(temp.Name(), path)
}

func (m *vpnManagedCCD) disableStatic(id string) (func() error, error) {
	path := filepath.Join(m.dir, id)
	previous, err := os.ReadFile(path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return nil, err
	}
	if string(previous) == disabledStaticCCD {
		return nil, nil
	}
	if err := m.write(path, []byte(disabledStaticCCD), true); err != nil {
		return nil, err
	}
	return func() error {
		if missing {
			return os.Remove(path)
		}
		return m.write(path, previous, true)
	}, nil
}

func (m *vpnManagedCCD) remove(id, address string) (bool, error) {
	path, data, err := m.profile(id, address)
	if err != nil {
		return false, err
	}
	existing, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !bytes.Equal(existing, data) {
		return false, ErrConflict
	}
	if err := os.Remove(path); err != nil {
		return false, err
	}
	return true, nil
}

func (s Service) removeVPNHubSite(ctx context.Context, cfg *vpnConfig, hub *vpnHub, actor uint, id string) error {
	if !idOK(id) {
		return ErrInvalid
	}
	if cfg == nil || cfg.managed == nil || hub == nil {
		return ErrUnavailable
	}
	defer cfg.lockManagedSites()()

	static := cfg.Sites[id] != ""
	var site vpnManagedSite
	var restore func() error
	var readyToCommit bool
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		action := "vpn.hub.site.delete"
		if static {
			if _, err := siteByID(lock(tx), id); err != nil {
				return err
			}
			var err error
			restore, err = cfg.managed.disableStatic(id)
			if err != nil {
				return err
			}
			action = "vpn.hub.site.unlink"
		} else {
			if err := lock(tx).First(&site, "id = ?", id).Error; err != nil {
				return err
			}
			removed, err := cfg.managed.remove(site.ID, site.TunnelAddress)
			if err != nil {
				return err
			}
			if removed {
				restore = func() error { return cfg.managed.ensure(site.ID, site.TunnelAddress) }
			}
		}
		if err := disconnectInstallation(tx, id, actor); err != nil {
			return err
		}
		if err := hub.disconnectSite(ctx, id); err != nil {
			return err
		}
		if err := tx.Delete(&vpnEnrollment{}, "site_id = ?", id).Error; err != nil {
			return err
		}
		if err := tx.Delete(&alertSourceToken{}, "site_id = ?", id).Error; err != nil {
			return err
		}
		if !static {
			if err := tx.Delete(&site).Error; err != nil {
				return err
			}
		}
		if err := recordAudit(tx, Audit{ActorID: actor, SiteID: id, Action: action}); err != nil {
			return err
		}
		readyToCommit = true
		return nil
	})
	if err != nil && restore != nil {
		if !readyToCommit {
			return errors.Join(err, restore())
		}
		// Keep a static client disabled if commit outcome is uncertain.
		if !static {
			check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			checkErr := s.DB.WithContext(check).First(&site, "id = ?", id).Error
			if checkErr == nil {
				return errors.Join(err, restore())
			}
			if !errors.Is(checkErr, gorm.ErrRecordNotFound) {
				return errors.Join(err, checkErr)
			}
		}
	}
	return err
}
