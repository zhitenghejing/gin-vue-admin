package sitecontrol

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"gorm.io/gorm"
)

const call123HTTP = "http://usk-k5.call123.net:9103/callmanager/call!internal"

// Only the administrator-only settings endpoint exposes phone numbers. Keep
// them out of the shared assignment directory.
type onCallEngineer struct {
	EngineerCandidate `gorm:"embedded"`
	TenantID          string `json:"tenantId"`
	EmployeeID        string `json:"employeeId,omitempty"`
	Phone             string `json:"phone"`
}

func assignedUsers(db *gorm.DB) *gorm.DB {
	return dispatchUsers(db).
		Joins("JOIN site_control_customer_assignments AS a ON a.admin_user_id = usr.id AND a.active = ?", true).
		Select(dispatchProfile + ", usr.phone, a.tenant_id")
}

func customerContacts(db *gorm.DB) *gorm.DB {
	return db.Table("site_control_people AS p").
		Joins("LEFT JOIN site_control_employee_openings AS o ON o.id = p.id AND o.tenant_id = p.tenant_id AND o.state = ? AND o.issuer = p.issuer AND o.subject = p.subject", openingReady).
		Where("p.kind = ? AND p.active = ?", Employee, true).
		Select("p.tenant_id, p.id AS employee_id, p.name, COALESCE(NULLIF(o.username, ''), p.local_username) AS username, o.phone")
}

func (s Service) onCallEngineers(db *gorm.DB) ([]onCallEngineer, error) {
	var engineers, employees []onCallEngineer
	if err := assignedUsers(db).Order("a.tenant_id, usr.username, usr.id").Scan(&engineers).Error; err != nil {
		return nil, err
	}
	if err := customerContacts(db).Order("p.tenant_id, p.name, p.id").Scan(&employees).Error; err != nil {
		return nil, err
	}
	return append(engineers, employees...), nil
}

func contactAccount(tx *gorm.DB, tenant string, c onCallContact) (onCallEngineer, error) {
	var account onCallEngineer
	var q *gorm.DB
	switch {
	case c.EngineerID != 0 && c.EmployeeID == "":
		q = assignedUsers(tx).Where("a.tenant_id = ? AND usr.id = ?", tenant, c.EngineerID)
	case c.EngineerID == 0 && idOK(c.EmployeeID):
		q = customerContacts(tx).Where("p.tenant_id = ? AND p.id = ?", tenant, c.EmployeeID)
	default:
		return account, ErrInvalid
	}
	result := q.Limit(1).Scan(&account)
	if result.Error != nil {
		return account, result.Error
	}
	if result.RowsAffected == 0 {
		return account, ErrDenied
	}
	return account, nil
}

func (s Service) resolveContacts(tx *gorm.DB, p *onCallPolicy) error {
	if p.AfterHours == nil {
		return nil
	}
	seen := map[string]bool{}
	for i := range p.AfterHours.Contacts {
		c := &p.AfterHours.Contacts[i]
		if c.EngineerID == 0 && c.EmployeeID == "" {
			continue
		}
		key := fmt.Sprintf("%d/%d/%s", c.Level, c.EngineerID, c.EmployeeID)
		if seen[key] {
			return fmt.Errorf("%w，同一级不能重复选择同一账号", ErrInvalid)
		}
		seen[key] = true
		account, err := contactAccount(tx, p.TenantID, *c)
		if err == ErrDenied {
			if !p.Enabled {
				continue
			}
			return fmt.Errorf("%w，请重新选择本客户已派工的工程师或已启用的客户账号", ErrInvalid)
		}
		if err != nil {
			return err
		}
		c.Name = account.Name
		if c.Phone == "" {
			c.Phone = strings.Join(strings.Fields(account.Phone), "")
		}
	}
	return nil
}

type customerGateway struct {
	Endpoint   string `json:"endpoint"`
	EntID      string `json:"entid"`
	CallerID   string `json:"callid"`
	TTSContent string `json:"ttscontent,omitempty"`
}

func (s Service) endpoints() []string {
	list := []string{call123HTTP}
	if s.onCall.provider() == call123 && strings.HasPrefix(s.onCall.Endpoint, "https://") {
		list = append([]string{s.onCall.Endpoint}, list...)
	}
	return list
}

func (s Service) gatewayAvailable(p onCallPolicy) bool {
	if p.Gateway == nil {
		// Only the legacy weekly callback protocol uses the shared HTTPS client.
		return p.AfterHours == nil && p.Mode == "" && s.onCall != nil && s.onCall.provider() == ""
	}
	return p.Mode == call123
}

func (s Service) validGateway(g customerGateway) bool {
	if len(g.TTSContent) > 256 || strings.ContainsAny(g.TTSContent, "\r\n\x00") {
		return false
	}
	for _, v := range []string{g.EntID, g.CallerID} {
		if v == "" || len(v) > 128 || strings.ContainsAny(v, " \t\r\n?&#") {
			return false
		}
	}
	for _, endpoint := range s.endpoints() {
		if g.Endpoint == endpoint {
			return true
		}
	}
	return publicEndpoint(g.Endpoint)
}

func (p onCallPolicy) credentialScope() string {
	return "oncall:" + p.TenantID + ":" + p.Mode + ":" + p.Gateway.Endpoint + ":" + p.Gateway.EntID
}

// Only the administrator's editor, explicit saves and manual tests use a
// template. Automatic dispatch requires saved per-customer credentials.
type customerGatewaySeed struct {
	customerGateway
	Password string `json:"passid"`
}

func (s Service) customerGatewaySeed() (*customerGatewaySeed, error) {
	path := strings.TrimSpace(os.Getenv("GVA_ONCALL_TEMPLATE"))
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, ErrUnavailable
	}
	var seed customerGatewaySeed
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil || runtime.OpenSiteGateway("oncall:customer-template:v1", strings.TrimSpace(string(raw)), &seed) != nil || !s.validGateway(seed.customerGateway) || seed.Password == "" {
		return nil, fmt.Errorf("%w，请检查客户电话接口初始配置", ErrUnavailable)
	}
	return &seed, nil
}

func (s Service) prefillGateway(target *customerGateway) (*customerGatewaySeed, error) {
	seed, err := s.customerGatewaySeed()
	if err != nil || seed == nil {
		return nil, err
	}
	if target != nil && (target.Endpoint != seed.Endpoint || target.EntID != seed.EntID) {
		return nil, fmt.Errorf("%w，更换接口账号或地址后请填写口令", ErrInvalid)
	}
	return seed, nil
}

func (s Service) saveGateway(p *onCallPolicy, prior onCallPolicy) error {
	p.SealedPass = ""
	if prior.Gateway == nil && p.AfterHours != nil && p.GatewayPassword == "" && (p.Gateway != nil || !p.Enabled) {
		seed, err := s.prefillGateway(p.Gateway)
		if err != nil {
			return err
		}
		if seed != nil {
			if p.Gateway == nil {
				p.Gateway = &seed.customerGateway
			}
			p.GatewayPassword = seed.Password
		}
	}
	if p.Gateway == nil {
		if prior.Gateway != nil || p.GatewayPassword != "" {
			return fmt.Errorf("%w，请填写客户电话接口", ErrInvalid)
		}
		return nil
	}
	if p.AfterHours == nil || !s.validGateway(*p.Gateway) {
		return fmt.Errorf("%w，请使用公网 HTTPS 或原供应商地址，并检查接口参数", ErrInvalid)
	}
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		return ErrUnavailable
	}
	if p.GatewayPassword == "" {
		if prior.Gateway == nil || prior.SealedPass == "" || p.credentialScope() != prior.credentialScope() {
			return fmt.Errorf("%w，新增接口或更换账号、地址后请填写接口口令", ErrInvalid)
		}
		p.SealedPass = prior.SealedPass
		return nil
	}
	if len(p.GatewayPassword) > 256 || strings.TrimSpace(p.GatewayPassword) == "" {
		return ErrInvalid
	}
	p.SealedPass, err = runtime.SealSiteGateway(p.credentialScope(), p.GatewayPassword)
	p.GatewayPassword = ""
	if err != nil {
		return ErrUnavailable
	}
	return nil
}

func (s Service) gatewayFor(p onCallPolicy) (*callGateway, error) {
	if !s.gatewayAvailable(p) {
		return nil, ErrUnavailable
	}
	if p.Gateway == nil {
		return s.onCall, nil
	}
	if !s.validGateway(*p.Gateway) {
		return nil, ErrUnavailable
	}
	password, err := p.openPass()
	if err != nil {
		return nil, err
	}
	return s.customerCall123(*p.Gateway, password)
}

func (p onCallPolicy) openPass() (string, error) {
	var password string
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil || runtime.OpenSiteGateway(p.credentialScope(), p.SealedPass, &password) != nil {
		return "", ErrUnavailable
	}
	return password, nil
}

func (s Service) customerCall123(c customerGateway, password string) (*callGateway, error) {
	g := &callGateway{Provider: call123, Endpoint: c.Endpoint, EntID: c.EntID, CallerID: c.CallerID, TTSContent: c.TTSContent, PassID: password, AllowHTTP: c.Endpoint == call123HTTP}
	if err := g.initLiveClient(); err != nil {
		return nil, err
	}
	// Reuse only the transport for a configured HTTPS endpoint, never its credentials.
	if s.onCall.provider() == call123 && s.onCall.Endpoint == c.Endpoint && s.onCall.client != nil {
		g.client.Transport = s.onCall.client.Transport
	} else if c.Endpoint != call123HTTP {
		g.client.Transport = &http.Transport{DisableKeepAlives: true, DialContext: (&net.Dialer{Control: checkPublicIP}).DialContext}
	}
	return g, nil
}

// The old preview mode was part of the encryption scope. Rebind each stored
// password before the worker starts. Never replay a preview incident as live.
func (s Service) migratePreviewPolicies() error {
	var tenants []string
	if err := s.DB.Model(&onCallPolicy{}).Where("mode = ?", callPreview).Pluck("tenant_id", &tenants).Error; err != nil {
		return err
	}
	var failures []error
	for _, tenant := range tenants {
		err := s.DB.Transaction(func(tx *gorm.DB) error {
			p, err := findPolicy(lock(tx), tenant)
			if err != nil || p.Mode != callPreview {
				return err
			}
			if p.Gateway != nil {
				password, err := p.openPass()
				if err != nil {
					return err
				}
				prior := p
				p.Mode, p.GatewayPassword = call123, password
				if err := s.saveGateway(&p, prior); err != nil {
					return err
				}
			} else if p.Enabled || p.SealedPass != "" {
				return ErrInvalid
			}
			result := tx.Model(&onCallPolicy{}).Where("tenant_id = ? AND version = ? AND mode = ?", tenant, p.Version, callPreview).
				Updates(map[string]any{"mode": call123, "sealed_pass": p.SealedPass, "version": p.Version + 1})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrConflict
			}
			if err := stopOnCall(tx.Where("tenant_id = ? AND call_mode = ?", tenant, callPreview)); err != nil {
				return err
			}
			return recordAudit(tx, Audit{TenantID: tenant, Action: "alert.oncall.migrate"})
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("tenant %s: %w", tenant, err))
		}
	}
	return errors.Join(failures...)
}
