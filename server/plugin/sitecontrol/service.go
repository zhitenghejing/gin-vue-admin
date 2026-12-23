package sitecontrol

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	identityService "github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrInvalid     = errors.New("站点权限参数无效")
	ErrDenied      = errors.New("站点访问未授权")
	errSelfGrant   = fmt.Errorf("%w，请由其他管理员开通或续期本人的站点访问权限", ErrDenied)
	ErrConflict    = errors.New("站点状态已改变，请刷新后重试")
	ErrUnavailable = errors.New("站点尚未同步或不可用")
)

type Service struct {
	onCall     *callGateway
	automation *siteAutomation
	DB         *gorm.DB
	Issuer     string
}

func (s Service) Migrate() error {
	if err := s.DB.AutoMigrate(&wechatLoginClient{}, &wechatSetting{}, &Tenant{}, &Site{}, &MachineIdentity{}, &Person{}, &CustomerAssignment{}, &Grant{},
		&GrantRevision{}, &Launch{}, &LaunchReceipt{}, &Audit{}, &Invitation{}, &EmployeeOpening{}, &vpnEnrollment{}, &vpnManagedSite{},
		&onCallPolicy{}, &alertMessage{}, &alertSourceToken{}, &vpnServerSelection{}, &siteOIDC{}, &nativeOIDCClient{}, &issuedSitePair{}, &siteInstallation{}, &customerLoginFlow{}, &customerSiteSession{}, &identityResource{}); err != nil {
		return err
	}
	return migrateCustomerAssignments(s.DB)
}

func lock(db *gorm.DB) *gorm.DB {
	return db.Clauses(clause.Locking{Strength: "UPDATE"})
}

func canonicalHTTPS(raw string) (*url.URL, error) {
	value, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || value.Scheme != "https" || value.Hostname() == "" || value.User != nil ||
		value.RawQuery != "" || value.ForceQuery || value.Fragment != "" || value.RawPath != "" {
		return nil, ErrInvalid
	}
	return value, nil
}

func fingerprint(raw string) (string, bool) {
	normalized := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), ":", ""))
	decoded, err := hex.DecodeString(normalized)
	return normalized, err == nil && len(decoded) == sha256.Size
}

func textField(raw *string, max int) bool {
	*raw = strings.TrimSpace(*raw)
	return *raw != "" && utf8.RuneCountInString(*raw) <= max
}

func idOK(id string) bool {
	_, err := uuid.Parse(id)
	return err == nil && len(id) == 36
}

func orderedGroups(groups []int64) ([]int64, error) {
	if len(groups) > 10000 {
		return nil, ErrInvalid
	}
	result := append([]int64{}, groups...)
	for _, id := range result {
		if id < 1 {
			return nil, ErrInvalid
		}
	}
	slices.Sort(result)
	return slices.Compact(result), nil
}

func recordAudit(db *gorm.DB, a Audit) error {
	a.ID, a.At = uuid.NewString(), time.Now().UTC()
	return db.Create(&a).Error
}

func siteByID(db *gorm.DB, id string) (Site, error) {
	var site Site
	err := db.First(&site, "id = ?", id).Error
	return site, err
}

func personByID(db *gorm.DB, id string) (Person, error) {
	var person Person
	err := db.First(&person, "id = ?", id).Error
	return person, err
}

func (s Service) SaveTenant(ctx context.Context, actor uint, input Tenant) (Tenant, error) {
	if !textField(&input.Name, 255) || input.ID != "" && !idOK(input.ID) {
		return Tenant{}, ErrInvalid
	}
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if input.ID == "" {
			input.ID = uuid.NewString()
			input.CreatedBy = actor
			if err := tx.Create(&input).Error; err != nil {
				return err
			}
		} else {
			var prior Tenant
			if err := lock(tx).First(&prior, "id = ?", input.ID).Error; err != nil {
				return err
			}
			if err := tx.Model(&prior).Update("name", input.Name).Error; err != nil {
				return err
			}
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "tenant.save"})
	})
	return input, err
}

type SiteInput struct {
	ExpectedVersion    uint64  `json:"expectedVersion"`
	ConfirmRevocation  bool    `json:"confirmRevocation"`
	ConfirmScope       bool    `json:"confirmScope"`
	MobileOnly         bool    `json:"mobileOnly"`
	AutoConnect        bool    `json:"autoConnect"`
	LocalOrigin        string  `json:"localOrigin"`
	ID                 string  `json:"id"`
	TenantID           string  `json:"tenantId"`
	Name               string  `json:"name"`
	RemoteOrigin       string  `json:"remoteOrigin"`
	Consent            string  `json:"consent"`
	AgentFingerprint   string  `json:"agentFingerprint"`
	GatewayFingerprint string  `json:"gatewayFingerprint"`
	ApprovedGroupIDs   []int64 `json:"approvedGroupIds"`
	MobileEnabled      bool    `json:"mobileEnabled"`
	NotifyEnabled      bool    `json:"notifyEnabled"`
}

func (s Service) SaveSite(ctx context.Context, actor uint, input SiteInput) (Site, error) {
	if !textField(&input.Name, 255) || !textField(&input.Consent, 1024) || !idOK(input.TenantID) ||
		input.ID != "" && !idOK(input.ID) {
		return Site{}, ErrInvalid
	}
	if input.AutoConnect && input.ID == "" {
		return s.createAutomaticSite(ctx, actor, input)
	}
	var remote, agent, gateway string
	var install siteInstallation
	if !input.AutoConnect {
		entry, err := canonicalHTTPS(input.RemoteOrigin)
		if err != nil || entry.Path != "" && entry.Path != "/" || len(entry.Host) > 220 {
			return Site{}, errSiteRemote
		}
		remote = "https://" + strings.ToLower(entry.Host)
		var agentOK, gatewayOK bool
		agent, agentOK = fingerprint(input.AgentFingerprint)
		gateway, gatewayOK = fingerprint(input.GatewayFingerprint)
		if !agentOK || !gatewayOK || agent == gateway {
			return Site{}, ErrInvalid
		}
	}
	approved, err := orderedGroups(input.ApprovedGroupIDs)
	if err != nil {
		return Site{}, err
	}
	site := Site{ID: input.ID, TenantID: input.TenantID, Name: input.Name, Consent: input.Consent,
		RemoteOrigin: remote, AgentFingerprint: agent, GatewayFingerprint: gateway,
		ApprovedGroupIDs: approved, MobileEnabled: input.MobileEnabled, NotifyEnabled: input.NotifyEnabled}
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var tenant Tenant
		if err := lock(tx).First(&tenant, "id = ?", site.TenantID).Error; err != nil {
			return err
		}
		var existingSite int64
		if err := tx.Model(&Site{}).Where("tenant_id = ? AND id <> ?", site.TenantID, site.ID).Count(&existingSite).Error; err != nil {
			return err
		}
		if existingSite != 0 {
			return ErrConflict
		}
		var replaceMachines bool
		if site.ID == "" {
			site.ID, site.Version = uuid.NewString(), 1
			replaceMachines = true
			if err := tx.Create(&site).Error; err != nil {
				return err
			}
		} else {
			prior, err := siteByID(lock(tx), site.ID)
			if err != nil {
				return err
			}
			if prior.TenantID != site.TenantID || input.ExpectedVersion != 0 && prior.Version != input.ExpectedVersion {
				return ErrConflict
			}
			result := tx.Where("site_id = ?", prior.ID).Limit(1).Find(&install)
			if result.Error != nil {
				return result.Error
			}
			originalLAN := install.LocalOrigin
			if input.AutoConnect != (install.SiteID != "") {
				return ErrConflict
			}
			if input.AutoConnect {
				if input.RemoteOrigin != "" && input.RemoteOrigin != prior.RemoteOrigin || input.AgentFingerprint != "" && input.AgentFingerprint != prior.AgentFingerprint || input.GatewayFingerprint != "" && input.GatewayFingerprint != prior.GatewayFingerprint {
					return ErrConflict
				}
				if input.LocalOrigin != "" && input.LocalOrigin != install.LocalOrigin {
					local, err := lanOrigin(input.LocalOrigin)
					if err != nil {
						return err
					}
					install.LocalOrigin = local
					if err = tx.Model(&install).Update("local_origin", local).Error; err != nil {
						return err
					}
				}
				agent, gateway = prior.AgentFingerprint, prior.GatewayFingerprint
				site.RemoteOrigin, site.AgentFingerprint, site.GatewayFingerprint = prior.RemoteOrigin, agent, gateway
			}
			if prior.RemoteOrigin != site.RemoteOrigin {
				var count int64
				if err := tx.Model(&siteOIDC{}).Where("site_id = ?", site.ID).Count(&count).Error; err != nil {
					return err
				}
				if count != 0 {
					return ErrConflict
				}
			}
			replaceMachines = prior.AgentFingerprint != agent || prior.GatewayFingerprint != gateway
			consentChanged := prior.Consent != site.Consent
			groupsChanged := !slices.Equal(prior.ApprovedGroupIDs, approved)
			site.ScopeReviewRequired = prior.ScopeReviewRequired
			if input.ConfirmScope && prior.ScopeReviewRequired {
				if !siteFresh(prior, time.Now()) || len(prior.GroupIDs) == 0 || !slices.Equal(approved, intersectGroups(prior.GroupIDs, approved)) {
					return fmt.Errorf("%w，请先同步并重新核对业务组", ErrConflict)
				}
				site.ScopeReviewRequired = false
			} else if prior.ScopeReviewRequired && groupsChanged {
				return fmt.Errorf("%w，请明确确认重新配对后的业务组范围", ErrConflict)
			}
			// Channel changes use the dedicated partial update under the same site lock.
			if input.ExpectedVersion != 0 && (site.MobileEnabled != prior.MobileEnabled || site.NotifyEnabled != prior.NotifyEnabled) {
				return ErrConflict
			}
			critical := consentChanged || prior.RemoteOrigin != site.RemoteOrigin || replaceMachines
			if input.ExpectedVersion != 0 && (critical || groupsChanged) && !input.ConfirmRevocation {
				return fmt.Errorf("%w，请确认授权变更影响", ErrConflict)
			}
			if !critical && !groupsChanged && prior.Name == site.Name && originalLAN == install.LocalOrigin && prior.MobileEnabled == site.MobileEnabled && prior.NotifyEnabled == site.NotifyEnabled && prior.ScopeReviewRequired == site.ScopeReviewRequired {
				site = prior
				return nil
			}
			site.Version = prior.Version + 1
			site.GroupIDs = prior.GroupIDs
			site.ObservedAt = prior.ObservedAt
			if prior.RemoteOrigin == site.RemoteOrigin && !replaceMachines && !consentChanged {
				site.FailedPersonIDs, site.EmployeeSessionRevocation = prior.FailedPersonIDs, prior.EmployeeSessionRevocation
				site.ReadyVersion, site.ReadyGrantIDs, site.Healthy = prior.ReadyVersion, prior.ReadyGrantIDs, prior.Healthy
				site.GatewayHealthy, site.GatewayObservedAt = prior.GatewayHealthy, prior.GatewayObservedAt
				site.LocalWebScope, site.GatewayLocalWebScope = prior.LocalWebScope, prior.GatewayLocalWebScope
			}
			if err := tx.Save(&site).Error; err != nil {
				return err
			}
			// Consent and network identity changes require an explicit reissue.
			if critical {
				if err := revokeGrants(tx, actor, "site_id = ?", site.ID); err != nil {
					return err
				}
			} else if groupsChanged {
				if err := revokeGrants(tx, actor, "site_id = ? AND (channel <> ? OR web_scope <> ?)", site.ID, Web, SiteLocalWebScope); err != nil {
					return err
				}
			} else {
				disabled := make([]string, 0, 2)
				if prior.MobileEnabled && !site.MobileEnabled {
					disabled = append(disabled, Mobile)
				}
				if prior.NotifyEnabled && !site.NotifyEnabled {
					disabled = append(disabled, Notify)
				}
				if len(disabled) > 0 {
					if err := revokeGrants(tx, actor, "site_id = ? AND channel IN ?", site.ID, disabled); err != nil {
						return err
					}
				}
			}
		}
		if replaceMachines {
			if err := validateIssuedPair(tx, site.TenantID, agent, gateway); err != nil {
				return err
			}
			if err := tx.Where("site_id = ?", site.ID).Delete(&MachineIdentity{}).Error; err != nil {
				return err
			}
			identities := []MachineIdentity{{Fingerprint: agent, SiteID: site.ID, Kind: "agent"},
				{Fingerprint: gateway, SiteID: site.ID, Kind: "gateway"}}
			if err := tx.Create(&identities).Error; err != nil {
				return err
			}
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "site.save", SiteID: site.ID})
	})
	if err == nil && input.AutoConnect {
		install.describe(&site)
	}
	return site, err
}

func revokeGrants(tx *gorm.DB, actor uint, condition string, args ...any) error {
	var grants []Grant
	if err := lock(tx).Where("active = ?", true).Where(condition, args...).Order("id").Find(&grants).Error; err != nil {
		return err
	}
	for _, grant := range grants {
		grant.Active, grant.Version, grant.ActorID = false, grant.Version+1, actor
		if err := tx.Save(&grant).Error; err != nil {
			return err
		}
		if err := recordRevision(tx, grant); err != nil {
			return err
		}
		if err := recordAudit(tx, Audit{ActorID: actor, Action: "grant.revoke", SiteID: grant.SiteID, PersonID: grant.PersonID, GrantID: grant.ID}); err != nil {
			return err
		}
	}
	return nil
}

func recordRevision(tx *gorm.DB, grant Grant) error {
	return tx.Create(&GrantRevision{GrantID: grant.ID, Version: grant.Version, StartsAt: grant.StartsAt,
		EndsAt: grant.EndsAt, GroupIDs: grant.GroupIDs, WebScope: grant.WebScope, Consent: grant.Consent, Active: grant.Active,
		ActorID: grant.ActorID, At: time.Now().UTC()}).Error
}

func (s Service) GrantHistory(ctx context.Context, grantID string, page, pageSize int) ([]GrantRevision, int64, error) {
	if !idOK(grantID) {
		return nil, 0, ErrInvalid
	}
	query := s.DB.WithContext(ctx).Model(&GrantRevision{}).Where("grant_id = ?", grantID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []GrantRevision{}
	err := query.Order("version desc").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error
	return rows, total, err
}

func (site Site) ChannelEnabled(channel string) bool {
	switch channel {
	case Web:
		return true
	case Mobile:
		return site.MobileEnabled
	case Notify:
		return site.NotifyEnabled
	default:
		return false
	}
}

type PersonChange struct {
	Person
	ConfirmDeactivation bool   `json:"confirmDeactivation"`
	ExpectedSiteVersion uint64 `json:"expectedSiteVersion"`
}

func (s Service) SavePerson(ctx context.Context, actor uint, person Person) (Person, error) {
	return s.SavePersonChange(ctx, actor, PersonChange{Person: person})
}

func (s Service) SavePersonChange(ctx context.Context, actor uint, change PersonChange) (Person, error) {
	person := change.Person
	issuer, err := canonicalHTTPS(person.Issuer)
	if err != nil || len(issuer.String()) > 255 || !textField(&person.Name, 255) ||
		!textField(&person.Subject, 191) || person.ID != "" && !idOK(person.ID) {
		return Person{}, ErrInvalid
	}
	if person.Kind != Engineer && person.Kind != Employee {
		return Person{}, ErrInvalid
	}
	person.Issuer = issuer.String()
	person.LocalUsername = strings.TrimSpace(person.LocalUsername)
	if utf8.RuneCountInString(person.LocalUsername) > 160 ||
		person.Kind == Employee && (!idOK(person.TenantID) || person.AdminUserID != nil) ||
		person.Kind == Engineer && (person.TenantID != "" || person.LocalUsername != "") {
		return Person{}, ErrInvalid
	}
	if person.AdminUserID != nil && *person.AdminUserID == actor && !person.Active {
		return Person{}, ErrDenied
	}
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if person.Kind == Employee {
			var tenant Tenant
			if err := lock(tx).First(&tenant, "id = ?", person.TenantID).Error; err != nil {
				return err
			}
			if err := uniqueLegacyName(tx, person.TenantID, person.ID, person.LocalUsername); err != nil {
				return err
			}
		}
		var prior Person
		if person.ID != "" {
			var err error
			prior, err = personByID(lock(tx), person.ID)
			if err != nil {
				return err
			}
			if prior.TenantID != person.TenantID || prior.Kind != person.Kind || prior.Issuer != person.Issuer || prior.Subject != person.Subject {
				return ErrConflict
			}
		}
		if person.Kind == Employee && s.Issuer != "" {
			if person.Issuer != s.Issuer {
				return ErrInvalid
			}
			if err := identityService.ReserveCustomerEmployeeIdentity(tx, person.Issuer, person.Subject); err != nil {
				return err
			}
		}
		if person.AdminUserID != nil {
			var existing identity.IdentityAccount
			if err := tx.First(&existing, "issuer = ? AND subject = ? AND admin_user_id = ?",
				person.Issuer, person.Subject, *person.AdminUserID).Error; err != nil {
				return ErrDenied
			}
		}
		if person.ID == "" {
			person.ID = uuid.NewString()
			if err := tx.Create(&person).Error; err != nil {
				return err
			}
		} else {
			person.SessionVersion, person.PasswordResetPending = prior.SessionVersion, prior.PasswordResetPending
			if prior.Kind == Employee {
				var unfinished int64
				if err := tx.Model(&EmployeeOpening{}).Where("id = ? AND state <> ?", person.ID, openingReady).Count(&unfinished).Error; err != nil {
					return err
				}
				if unfinished != 0 {
					return ErrConflict
				}
			}
			if prior.LocalUsername != person.LocalUsername {
				var site Site
				if person.Kind != Employee || lock(tx).First(&site, "tenant_id = ?", person.TenantID).Error != nil ||
					site.ReadyVersion != site.Version || !siteFresh(site, time.Now()) || !slices.Contains(site.FailedPersonIDs, person.ID) {
					return ErrConflict
				}
				if err := recordAudit(tx, Audit{ActorID: actor, Action: "person.mapping-correct", SiteID: site.ID, PersonID: person.ID}); err != nil {
					return err
				}
			}
			if prior.Active && !person.Active {
				if person.Kind == Employee {
					var site Site
					if err := lock(tx).Where("tenant_id = ?", person.TenantID).Limit(1).Find(&site).Error; err != nil {
						return err
					}
					if !change.ConfirmDeactivation || site.Version != change.ExpectedSiteVersion {
						return fmt.Errorf("%w，请重新确认停用人员的授权影响", ErrConflict)
					}
				}
				person.SessionVersion++
			}
			if err := tx.Save(&person).Error; err != nil {
				return err
			}
		}
		sites := tx.Model(&Site{})
		if person.Kind == Employee {
			sites = sites.Where("tenant_id = ?", person.TenantID)
		} else {
			sites = sites.Where("tenant_id IN (?)", tx.Model(&CustomerAssignment{}).Select("tenant_id").Where("person_id = ?", person.ID))
		}
		if err := sites.Update("version", gorm.Expr("version + 1")).Error; err != nil {
			return err
		}
		if !person.Active {
			if err := revokeGrants(tx, actor, "person_id = ?", person.ID); err != nil {
				return err
			}
		}
		return recordAudit(tx, Audit{ActorID: actor, Action: "person.save", PersonID: person.ID})
	})
	return person, err
}

func uniqueLegacyName(tx *gorm.DB, tenantID, personID, username string) error {
	if username == "" {
		return nil
	}
	var count int64
	if err := tx.Model(&Person{}).Where("tenant_id = ? AND id <> ? AND LOWER(local_username) = ?",
		tenantID, personID, strings.ToLower(username)).Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return ErrConflict
	}
	return nil
}

func scopeAllowed(db *gorm.DB, site Site, person Person, webAccess bool) error {
	if !person.Active || person.PasswordResetPending {
		return ErrDenied
	}
	if person.Kind == Employee {
		if person.TenantID != site.TenantID {
			return ErrDenied
		}
		if webAccess {
			_, err := loadCustomerPerson(db, person.Issuer, person.Subject)
			return err
		}
		return nil
	}
	if err := currentEngineer(db, person, webAccess); err != nil {
		return err
	}
	var assignment CustomerAssignment
	err := db.First(&assignment, "tenant_id = ? AND admin_user_id = ? AND person_id = ? AND active = ?", site.TenantID, *person.AdminUserID, person.ID, true).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrDenied
	}
	return err
}

// EmployeeRosterStatus reports whether the site's current roster accepted this employee.
func (s Service) EmployeeRosterStatus(ctx context.Context, person Person) (string, error) {
	if person.Kind != Employee || person.ID == "" || person.TenantID == "" {
		return "", ErrInvalid
	}
	var site Site
	err := s.DB.WithContext(ctx).First(&site, "tenant_id = ?", person.TenantID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "no-site", nil
	}
	if err != nil {
		return "", err
	}
	if site.ReadyVersion != site.Version || !siteFresh(site, time.Now()) {
		return "syncing", nil
	}
	if slices.Contains(site.FailedPersonIDs, person.ID) {
		return "mapping-error", nil
	}
	return "synced", nil
}

func siteFresh(site Site, now time.Time) bool {
	return site.Healthy && !site.ObservedAt.IsZero() && now.Sub(site.ObservedAt) < 60*time.Second
}

func intersectGroups(available, requested []int64) []int64 {
	groups := []int64{}
	for _, id := range available {
		if slices.Contains(requested, id) {
			groups = append(groups, id)
		}
	}
	return groups
}

func allowedGroups(site Site) []int64 {
	if site.ScopeReviewRequired {
		return nil
	}
	if len(site.ApprovedGroupIDs) == 0 {
		return append([]int64{}, site.GroupIDs...)
	}
	return intersectGroups(site.GroupIDs, site.ApprovedGroupIDs)
}

func bump(db *gorm.DB, siteID string) error {
	return db.Model(&Site{}).Where("id = ?", siteID).Update("version", gorm.Expr("version + 1")).Error
}

type GrantInput struct {
	SelectedGroupIDs    []int64   `json:"selectedGroupIds,omitempty"`
	Restore             bool      `json:"restore"`
	ExpectedSiteVersion uint64    `json:"expectedSiteVersion"`
	ExpectedGroups      []int64   `json:"expectedGroups"`
	GrantID             string    `json:"grantId"`
	ExpectedVersion     uint64    `json:"expectedVersion"`
	PersonID            string    `json:"personId"`
	SiteID              string    `json:"siteId"`
	Channel             string    `json:"channel"`
	StartsAt            time.Time `json:"startsAt"`
	EndsAt              time.Time `json:"endsAt"`
	UpdateScope         bool      `json:"updateScope"`
	WebScope            string    `json:"webScope,omitempty"`
}

func (s Service) SaveGrant(ctx context.Context, actor uint, input GrantInput) (Grant, error) {
	if !idOK(input.PersonID) || !idOK(input.SiteID) ||
		input.GrantID != "" && (!idOK(input.GrantID) || input.ExpectedVersion == 0) ||
		input.GrantID == "" && input.ExpectedVersion != 0 ||
		input.Channel != Web && input.Channel != Mobile && input.Channel != Notify ||
		input.WebScope != "" && (input.Channel != Web || input.WebScope != SiteLocalWebScope || input.UpdateScope) ||
		input.StartsAt.IsZero() || !input.StartsAt.Before(input.EndsAt) || !time.Now().Before(input.EndsAt) {
		return Grant{}, ErrInvalid
	}
	db := s.DB.WithContext(ctx)
	priorPerson, err := personByID(db, input.PersonID)
	if err != nil {
		return Grant{}, err
	}
	var grant Grant
	err = db.Transaction(func(tx *gorm.DB) error {
		if priorPerson.AdminUserID != nil {
			var user identity.SysUser
			if err := lock(tx).First(&user, "id = ? AND enable = ?", *priorPerson.AdminUserID, 1).Error; err != nil {
				return ErrDenied
			}
		}
		person, err := personByID(lock(tx), input.PersonID)
		if err != nil {
			return err
		}
		if person.Kind == Engineer {
			if priorPerson.AdminUserID == nil || person.AdminUserID == nil || *priorPerson.AdminUserID != *person.AdminUserID {
				return ErrDenied
			}
			if *person.AdminUserID == actor {
				return errSelfGrant
			}
			if err := currentEngineer(tx, person, true); err != nil {
				return err
			}
		}
		site, err := siteByID(lock(tx), input.SiteID)
		if err != nil {
			return err
		}
		grant, err = saveGrantVersion(tx, actor, input, person, site)
		return err
	})
	return grant, err
}

// Employee Web cannot inherit the engineer-only site-local mode or a wildcard.
func validateEmployeeWeb(site Site, mode string, version uint64, groups []int64) error {
	switch {
	case mode != "":
		return fmt.Errorf("%w，员工 Web 不支持本地分配，请按院方批准的业务组授权", ErrInvalid)
	case site.ScopeReviewRequired:
		return fmt.Errorf("%w，请先在站点编辑中复核院方批准的业务组", ErrDenied)
	case len(site.ApprovedGroupIDs) == 0 || len(allowedGroups(site)) == 0:
		return fmt.Errorf("%w，请在站点编辑中明确选择院方已批准且已同步的业务组", ErrDenied)
	case version == 0 || len(groups) == 0 || !slices.Equal(groups, allowedGroups(site)):
		return fmt.Errorf("%w，请刷新并确认员工 Web 的业务组范围", ErrConflict)
	}
	return nil
}

func saveGrantVersion(tx *gorm.DB, actor uint, input GrantInput, person Person, site Site) (Grant, error) {
	var grant Grant
	if input.ExpectedSiteVersion != 0 && site.Version != input.ExpectedSiteVersion {
		return Grant{}, ErrConflict
	}
	if !site.ChannelEnabled(input.Channel) {
		switch input.Channel {
		case Mobile:
			return Grant{}, fmt.Errorf("%w，本站点未启用小程序，请在「微信配置」中启用", ErrDenied)
		case Notify:
			return Grant{}, fmt.Errorf("%w，本站点未启用公众号，请在「微信配置」中启用", ErrDenied)
		}
		return Grant{}, ErrDenied
	}
	if err := scopeAllowed(tx, site, person, input.Channel == Web); err != nil {
		return Grant{}, err
	}
	now := time.Now()
	if !siteFresh(site, now) {
		return Grant{}, ErrUnavailable
	}
	err := tx.First(&grant, "site_id = ? AND person_id = ? AND channel = ?", site.ID, person.ID, input.Channel).Error
	creating := errors.Is(err, gorm.ErrRecordNotFound)
	if creating {
		if input.GrantID != "" {
			return Grant{}, ErrConflict
		}
		grant.ID = uuid.NewString()
	} else if err != nil {
		return Grant{}, err
	} else if grant.ID != input.GrantID || grant.Version != input.ExpectedVersion {
		return Grant{}, ErrConflict
	}

	if input.Restore != (!creating && !grant.Active) {
		return Grant{}, fmt.Errorf("%w，已撤销记录须明确重新授权", ErrConflict)
	}
	webScope := grant.WebScope
	employeeWeb := person.Kind == Employee && input.Channel == Web
	if !employeeWeb && input.SelectedGroupIDs != nil {
		return Grant{}, fmt.Errorf("%w，仅员工 Web 可逐人选组", ErrInvalid)
	}
	if employeeWeb {
		if err := validateEmployeeWeb(site, input.WebScope, input.ExpectedSiteVersion, input.ExpectedGroups); err != nil {
			return Grant{}, err
		}
		if !creating && !input.UpdateScope && employeeScopeInvalid(site, person, grant) {
			return Grant{}, fmt.Errorf("%w，请管理员明确确认员工业务组并更新授权范围", ErrConflict)
		}
		webScope = ""
	} else if input.WebScope == SiteLocalWebScope || creating && input.Channel == Web && localWebScopeReady(site, now) {
		webScope = SiteLocalWebScope
	}
	scope := []int64{}
	switch webScope {
	case SiteLocalWebScope:
		if !localWebScopeReady(site, now) {
			return Grant{}, ErrUnavailable
		}
		if input.UpdateScope {
			return Grant{}, ErrInvalid
		}
	case "":
		if site.ScopeReviewRequired {
			return Grant{}, fmt.Errorf("%w，重新配对后请先在站点编辑中确认业务组", ErrDenied)
		}
		if employeeWeb {
			// The full preview was checked under the site lock. Only persist the explicit selection.
			selected, err := orderedGroups(input.SelectedGroupIDs)
			if err != nil || len(selected) == 0 || len(selected) != len(input.SelectedGroupIDs) {
				return Grant{}, fmt.Errorf("%w，请至少选择一个业务组且不能重复", ErrInvalid)
			}
			for _, id := range selected {
				if _, ok := slices.BinarySearch(input.ExpectedGroups, id); !ok {
					return Grant{}, fmt.Errorf("%w，请仅选择本站已批准且已同步的业务组", ErrDenied)
				}
			}
			if !creating && !input.UpdateScope && !slices.Equal(selected, grant.GroupIDs) {
				return Grant{}, fmt.Errorf("%w，续期或恢复须保持原范围，改组请明确确认", ErrConflict)
			}
			scope = selected
			break
		}
		scope = allowedGroups(site)
		if !creating && !input.UpdateScope {
			scope = slices.DeleteFunc(scope, func(group int64) bool { return !slices.Contains(grant.GroupIDs, group) })
		}
		if len(scope) == 0 {
			return Grant{}, ErrUnavailable
		}
	default:
		return Grant{}, ErrInvalid
	}
	if !employeeWeb && input.ExpectedSiteVersion != 0 && (!slices.Equal(input.ExpectedGroups, scope) || webScope != input.WebScope) {
		return Grant{}, fmt.Errorf("%w，授权范围已变更", ErrConflict)
	}
	grant.PersonID, grant.SiteID, grant.TenantID, grant.Channel = person.ID, site.ID, site.TenantID, input.Channel
	grant.Version, grant.SiteVersion = grant.Version+1, site.Version+1
	grant.StartsAt, grant.EndsAt = input.StartsAt.UTC(), input.EndsAt.UTC()
	grant.WebScope = webScope
	grant.GroupIDs, grant.Consent, grant.Active, grant.ActorID = scope, site.Consent, true, actor
	if err := tx.Save(&grant).Error; err != nil {
		return Grant{}, err
	}
	if err := recordRevision(tx, grant); err != nil {
		return Grant{}, err
	}
	if err := bump(tx, site.ID); err != nil {
		return Grant{}, err
	}
	return grant, recordAudit(tx, Audit{ActorID: actor, Action: "grant.save", SiteID: site.ID, PersonID: person.ID, GrantID: grant.ID})
}

func (s Service) Revoke(ctx context.Context, actor uint, grantID string) error {
	return s.revokeVersion(ctx, actor, grantID, 0)
}
func (s Service) revokeVersion(ctx context.Context, actor uint, grantID string, version uint64) error {
	if !idOK(grantID) {
		return ErrInvalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var grant Grant
		if err := tx.First(&grant, "id = ?", grantID).Error; err != nil {
			return err
		}
		if _, err := siteByID(lock(tx), grant.SiteID); err != nil {
			return err
		}
		if err := lock(tx).First(&grant, "id = ?", grantID).Error; err != nil {
			return err
		}
		if version != 0 && grant.Version != version {
			return ErrConflict
		}
		if !grant.Active {
			return nil
		}
		if err := revokeGrants(tx, actor, "id = ?", grantID); err != nil {
			return err
		}
		return bump(tx, grant.SiteID)
	})
}

func credentialDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func credentialSecret() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// UpdateChannels only writes the requested channels. The caller supplies the
// transaction so a template switch and the access change commit together.
func UpdateChannels(tx *gorm.DB, actor uint, id string, version uint64, mobile bool, notify *bool, confirmed bool) error {
	if !idOK(id) || version == 0 {
		return ErrConflict
	}
	site, err := siteByID(lock(tx), id)
	if err != nil {
		return err
	}
	if site.Version != version {
		return ErrConflict
	}
	disabled := []string{}
	if site.MobileEnabled && !mobile {
		disabled = append(disabled, Mobile)
	}
	if notify != nil {
		if site.NotifyEnabled && !*notify {
			disabled = append(disabled, Notify)
		}
		site.NotifyEnabled = *notify
	}
	if len(disabled) > 0 {
		if !confirmed {
			return fmt.Errorf("%w，请确认停用渠道将撤销现有授权", ErrConflict)
		}
		if err := revokeGrants(tx, actor, "site_id = ? AND channel IN ?", id, disabled); err != nil {
			return err
		}
	}
	if err := tx.Model(&site).Updates(map[string]any{"mobile_enabled": mobile, "notify_enabled": site.NotifyEnabled, "version": site.Version + 1}).Error; err != nil {
		return err
	}
	return recordAudit(tx, Audit{ActorID: actor, Action: "site.channels", SiteID: id, TenantID: site.TenantID})
}
