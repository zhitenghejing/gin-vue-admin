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

const (
	legacyCall123Path = "/callmanager/call!internal"
	call123Path       = "/callmanager/v2/call/internal"
	call123HTTP       = "http://usk-k5.call123.net:9103" + call123Path
)

func call123Endpoint(raw string) string {
	if origin, ok := strings.CutSuffix(raw, legacyCall123Path); ok {
		return origin + call123Path
	}
	return raw
}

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
	Callback   string `json:"callback,omitempty"` // 客户自定义完整回调 URL，留空使用当前环境默认地址
}

func (g customerGateway) callbackURL() string {
	if g.Callback != "" {
		return g.Callback
	}
	return defaultCall123CallbackURL()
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
	// Go sets RawPath for the literal '!' in Call123's filename. Validate
	// the public HTTPS directory separately and send the original URL unchanged.
	checkURL := g.Callback
	if dir, ok := strings.CutSuffix(checkURL, "/companyPhone!notice.act"); ok {
		checkURL = dir + "/"
	}
	if g.Callback != "" && (len(g.Callback) > 1024 || !publicEndpoint(checkURL) || strings.ContainsAny(g.Callback, " \t\r\n?#")) {
		return false
	}
	if len(g.TTSContent) > 256 || strings.ContainsAny(g.TTSContent, "\r\n\x00") {
		return false
	}
	if g.Endpoint != call123Endpoint(g.Endpoint) {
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
	if err != nil || runtime.OpenSiteGateway("oncall:customer-template:v1", strings.TrimSpace(string(raw)), &seed) != nil || seed.Password == "" {
		return nil, fmt.Errorf("%w，请检查客户电话接口初始配置", ErrUnavailable)
	}
	seed.Endpoint = call123Endpoint(seed.Endpoint)
	if !s.validGateway(seed.customerGateway) {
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
		return fmt.Errorf("%w，请检查接口参数，报警接口须为公网 HTTPS 或原供应商地址，回调地址须为公网 HTTPS", ErrInvalid)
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
	callback := c.callbackURL()
	if callback == "" {
		return nil, fmt.Errorf("%w，请检查公网报警地址", ErrUnavailable)
	}
	g := &callGateway{
		Provider: call123, Endpoint: c.Endpoint, EntID: c.EntID, CallerID: c.CallerID,
		TTSContent: c.TTSContent, CallbackURL: callback, PassID: password, AllowHTTP: c.Endpoint == call123HTTP,
	}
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

// Mode and endpoint are both part of the encryption scope. Rebind credentials
// before starting the worker. Only preview incidents must be cancelled.
func (s Service) migrateCallPolicies() error {
	var tenants []string
	if err := s.DB.Model(&onCallPolicy{}).Where("mode = ? OR (mode = ? AND gateway LIKE ?)", callPreview, call123, "%"+legacyCall123Path+"%").Pluck("tenant_id", &tenants).Error; err != nil {
		return err
	}
	var failures []error
	for _, tenant := range tenants {
		err := s.DB.Transaction(func(tx *gorm.DB) error {
			p, err := findPolicy(lock(tx), tenant)
			if err != nil {
				return err
			}
			preview := p.Mode == callPreview
			if !preview && (p.Mode != call123 || p.Gateway == nil || p.Gateway.Endpoint == call123Endpoint(p.Gateway.Endpoint)) {
				return nil
			}
			prior := p
			p.Mode = call123
			if p.Gateway != nil {
				password, err := prior.openPass()
				if err != nil {
					return err
				}
				gateway := *p.Gateway
				gateway.Endpoint = call123Endpoint(gateway.Endpoint)
				p.Gateway, p.GatewayPassword = &gateway, password
				if err := s.saveGateway(&p, prior); err != nil {
					return err
				}
			} else if p.Enabled || p.SealedPass != "" {
				return ErrInvalid
			}
			if preview {
				p.Version++
			}
			result := tx.Model(&onCallPolicy{}).Where("tenant_id = ? AND version = ? AND mode = ?", tenant, prior.Version, prior.Mode).
				Select("Gateway", "Mode", "SealedPass", "Version").Updates(&p)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrConflict
			}
			if preview {
				if err := stopOnCall(tx.Where("tenant_id = ? AND call_mode = ?", tenant, callPreview)); err != nil {
					return err
				}
			}
			return recordAudit(tx, Audit{TenantID: tenant, Action: "alert.oncall.migrate"})
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("tenant %s: %w", tenant, err))
		}
	}
	return errors.Join(failures...)
}

// Full destinations are encrypted separately from the masked alarm history.
// Only the administrator listing decrypts them. The read-only view never loads them.
func (r *callReceipt) sealDestination(phone string) error {
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		return err
	}
	r.SealedDestination, err = runtime.SealSiteGateway("oncall:dst:"+r.CallID, phone)
	return err
}

func loadDialedPhones(tx *gorm.DB, rows []alertMessage) error {
	calls := map[string]*onCallAttempt{}
	var ids []string
	for _, row := range rows {
		for i := range row.Calls {
			call := &row.Calls[i]
			if call.DialMode != "" && call.CSID != "" {
				calls[call.CallID] = call
				ids = append(ids, call.CSID)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		return nil
	} // Keep masked history available when keys are unavailable.
	for len(ids) > 0 {
		n := min(500, len(ids))
		var receipts []callReceipt
		if err := tx.Select("call_id", "sealed_destination").Where("csid IN ?", ids[:n]).Find(&receipts).Error; err != nil {
			return err
		}
		ids = ids[n:]
		for _, r := range receipts {
			if call := calls[r.CallID]; call != nil && r.SealedDestination != "" {
				var number string
				if runtime.OpenSiteGateway("oncall:dst:"+r.CallID, r.SealedDestination, &number) == nil {
					call.DialedPhone = number
				}
			}
		}
	}
	return nil
}
