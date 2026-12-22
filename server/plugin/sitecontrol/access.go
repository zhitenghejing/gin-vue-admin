package sitecontrol

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"time"

	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type Actor struct {
	ID          uint
	SessionID   string
	Issuer      string
	Subject     string
	authorityID uint
}

func (s Service) Actor(ctx context.Context, userID uint, sessionID string) (Actor, error) {
	if userID == 0 || sessionID == "" {
		return Actor{}, ErrDenied
	}
	return loadActor(s.DB.WithContext(ctx), userID, sessionID)
}

func loadActor(db *gorm.DB, userID uint, sessionID string) (Actor, error) {
	var session identity.AuthSession
	if err := db.First(&session, "id = ? AND user_id = ? AND kind = ? AND expires_at > ? AND revoked_at IS NULL",
		sessionID, userID, "admin", time.Now().UTC()).Error; err != nil {
		return Actor{}, ErrDenied
	}
	var assigned int64
	if err := db.Table("sys_user_authority AS membership").
		Joins("JOIN sys_authorities AS company_role ON company_role.authority_id = membership.sys_authority_authority_id AND company_role.deleted_at IS NULL").
		Where("membership.sys_user_id = ? AND membership.sys_authority_authority_id = ?", userID, session.AuthorityID).
		Count(&assigned).Error; err != nil || assigned == 0 {
		return Actor{}, ErrDenied
	}
	var linked identity.IdentityAccount
	if err := db.Joins("JOIN console_admissions AS admission ON admission.identity_account_id = identity_accounts.id AND admission.active = ?", true).
		Joins("JOIN sys_users AS usr ON usr.id = identity_accounts.admin_user_id AND usr.enable = ? AND usr.deleted_at IS NULL", 1).
		First(&linked, "identity_accounts.id = ? AND identity_accounts.admin_user_id = ?", session.IdentityAccountID, userID).Error; err != nil ||
		linked.CustomerEmployee || linked.AdminDisablePending {
		return Actor{}, ErrDenied
	}
	return Actor{ID: userID, SessionID: sessionID, Issuer: linked.Issuer, Subject: linked.Subject, authorityID: session.AuthorityID}, nil
}

func personForActor(db *gorm.DB, actor Actor) (Person, error) {
	if actor.ID == 0 {
		person, err := customerSessionPerson(db, actor.SessionID)
		if err != nil || person.Issuer != actor.Issuer || person.Subject != actor.Subject {
			return Person{}, ErrDenied
		}
		return person, nil
	}
	var person Person
	err := db.First(&person, "admin_user_id = ? AND issuer = ? AND subject = ? AND active = ? AND kind = ?",
		actor.ID, actor.Issuer, actor.Subject, true, Engineer).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Person{}, ErrDenied
	}
	if err != nil {
		return Person{}, err
	}
	return person, currentEngineer(db, person, true)
}

func grantSessionActor(db *gorm.DB, person Person, sessionID string) (Actor, error) {
	if person.Kind == Employee {
		current, err := customerSessionPerson(db, sessionID)
		if err != nil || current.ID != person.ID {
			return Actor{}, ErrDenied
		}
		return Actor{SessionID: sessionID, Issuer: current.Issuer, Subject: current.Subject}, nil
	}
	if person.AdminUserID == nil {
		return Actor{}, ErrDenied
	}
	actor, err := loadActor(db, *person.AdminUserID, sessionID)
	if err != nil || actor.Issuer != person.Issuer || actor.Subject != person.Subject {
		return Actor{}, ErrDenied
	}
	return actor, nil
}

// Do not rewrite historical data. Pre-fix employee grants need a versioned
// operator decision. A stored, explicit legacy group list is never expanded.
func employeeScopeInvalid(site Site, person Person, grant Grant) bool {
	if grant.Channel != Web || person.Kind == Engineer {
		return false
	}
	if person.Kind != Employee || person.TenantID != site.TenantID || grant.WebScope != "" || len(grant.GroupIDs) == 0 || site.ScopeReviewRequired {
		return true
	}
	for _, id := range grant.GroupIDs {
		if id <= 0 || len(site.ApprovedGroupIDs) > 0 && !slices.Contains(site.ApprovedGroupIDs, id) {
			return true
		}
	}
	return false
}

func grantCurrent(db *gorm.DB, site Site, person Person, grant Grant, now time.Time) error {
	if employeeScopeInvalid(site, person, grant) || !site.ChannelEnabled(grant.Channel) || !grant.Active || grant.Consent != site.Consent || now.Before(grant.StartsAt) || !now.Before(grant.EndsAt) ||
		grant.SiteID != site.ID || grant.TenantID != site.TenantID || grant.PersonID != person.ID {
		return ErrDenied
	}
	if grant.WebScope == "" && len(grant.GroupIDs) == 0 ||
		grant.WebScope != "" && (grant.Channel != Web || grant.WebScope != SiteLocalWebScope || len(grant.GroupIDs) != 0) {
		return ErrDenied
	}
	if err := scopeAllowed(db, site, person, grant.Channel == Web); err != nil {
		return err
	}
	return nil
}

func gatewayFresh(site Site, now time.Time) bool {
	return site.GatewayHealthy && !site.GatewayObservedAt.IsZero() && now.Sub(site.GatewayObservedAt) < time.Minute
}

func localWebScopeReady(site Site, now time.Time) bool {
	return site.LocalWebScope && site.GatewayLocalWebScope && siteFresh(site, now) && gatewayFresh(site, now)
}

func grantReady(site Site, grant Grant, now time.Time) error {
	if grantPendingReason(site, grant, now) != "" {
		return ErrUnavailable
	}
	return nil
}

// Keep the engineer's status consistent with launch checks. Never expose
// another person's mapping, group identifiers or site credentials.
func grantPendingReason(site Site, grant Grant, now time.Time) string {
	switch {
	case !siteFresh(site, now):
		return "site-offline"
	case grant.Channel == Web && !gatewayFresh(site, now):
		return "gateway-offline"
	case site.ReadyVersion < grant.SiteVersion:
		return "version-pending"
	case grantMappingFailed(site, grant):
		return "mapping-error"
	case grant.WebScope == SiteLocalWebScope && !localWebScopeReady(site, now):
		return "local-scope-pending"
	case !slices.Contains(site.ReadyGrantIDs, grant.ID):
		return "grant-pending"
	}
	if grant.WebScope != SiteLocalWebScope {
		allowed := allowedGroups(site)
		for _, group := range grant.GroupIDs {
			if !slices.Contains(allowed, group) {
				return "group-unavailable"
			}
		}
	}
	return ""
}

type MySite struct {
	TenantID      string    `json:"tenantId"`
	TenantName    string    `json:"tenantName"`
	SiteID        string    `json:"siteId"`
	SiteName      string    `json:"siteName"`
	State         string    `json:"state"`
	PendingReason string    `json:"pendingReason,omitempty"`
	Healthy       bool      `json:"healthy"`
	EndsAt        time.Time `json:"endsAt,omitempty"`
}

func (s Service) MySites(ctx context.Context, actor Actor) ([]MySite, error) {
	db := s.DB.WithContext(ctx)
	person, err := personForActor(db, actor)
	if errors.Is(err, ErrDenied) {
		return []MySite{}, nil
	}
	if err != nil {
		return nil, err
	}
	assignedTenants := func() *gorm.DB {
		return db.Model(&CustomerAssignment{}).Select("tenant_id").
			Where("admin_user_id = ? AND person_id = ? AND active = ?", actor.ID, person.ID, true)
	}
	var tenants []Tenant
	if err := db.Where("id IN (?)", assignedTenants()).Order("name, id").Find(&tenants).Error; err != nil {
		return nil, err
	}
	var sites []Site
	if err := db.Where("tenant_id IN (?)", assignedTenants()).Find(&sites).Error; err != nil {
		return nil, err
	}
	sitesByTenant := make(map[string]Site, len(sites))
	for _, site := range sites {
		sitesByTenant[site.TenantID] = site
	}
	items := make([]MySite, 0, len(tenants))
	now := time.Now()
	for _, tenant := range tenants {
		site, exists := sitesByTenant[tenant.ID]
		if !exists {
			items = append(items, MySite{TenantID: tenant.ID, TenantName: tenant.Name, State: "no-site"})
			continue
		}
		item := MySite{TenantID: tenant.ID, TenantName: tenant.Name, SiteID: site.ID,
			SiteName: site.Name, State: "unauthorized", Healthy: siteFresh(site, now) && gatewayFresh(site, now)}
		var grant Grant
		err := db.First(&grant, "person_id = ? AND site_id = ? AND channel = ?", person.ID, site.ID, Web).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		if err == nil && grant.Active {
			item.EndsAt = grant.EndsAt
			switch {
			case !now.Before(grant.EndsAt):
				item.State = "expired"
			case now.Before(grant.StartsAt):
				item.State = "scheduled"
			case grantCurrent(db, site, person, grant, now) != nil:
				item.State = "unauthorized"
			default:
				item.PendingReason = grantPendingReason(site, grant, now)
				switch item.PendingReason {
				case "":
					item.State = "ready"
				case "site-offline", "gateway-offline":
					item.State = "offline"
				case "mapping-error":
					item.State = "mapping-error"
				default:
					item.State = "syncing"
				}
			}
		}
		items = append(items, item)
	}
	return items, nil
}

func grantMappingFailed(site Site, grant Grant) bool {
	return site.ReadyVersion >= grant.SiteVersion && slices.Contains(site.FailedPersonIDs, grant.PersonID)
}

type LaunchResult struct {
	URL       string `json:"url"`
	RequestID string `json:"requestId"`
}

func (s Service) StartLaunch(ctx context.Context, actor Actor, siteID string) (LaunchResult, error) {
	if !idOK(siteID) {
		return LaunchResult{}, ErrInvalid
	}
	secret, err := credentialSecret()
	if err != nil {
		return LaunchResult{}, err
	}
	requestID := uuid.NewString()
	result := LaunchResult{RequestID: requestID}
	var personID string
	db := s.DB.WithContext(ctx)
	err = db.Transaction(func(tx *gorm.DB) error {
		person, err := personForActor(tx, actor)
		if err != nil {
			return err
		}
		personID = person.ID
		site, err := siteByID(lock(tx), siteID)
		if err != nil {
			return ErrDenied
		}
		var grant Grant
		if err := tx.First(&grant, "person_id = ? AND site_id = ? AND channel = ?", person.ID, site.ID, Web).Error; err != nil {
			return ErrDenied
		}
		now := time.Now().UTC()
		if err := grantCurrent(tx, site, person, grant, now); err != nil {
			return err
		}
		if err := grantReady(site, grant, now); err != nil {
			return err
		}
		expiresAt := now.Add(2 * time.Minute)
		if grant.EndsAt.Before(expiresAt) {
			expiresAt = grant.EndsAt
		}
		launch := Launch{Digest: credentialDigest(secret), RequestID: requestID, GrantID: grant.ID,
			Version: grant.Version, SessionID: actor.SessionID, ExpiresAt: expiresAt}
		if err := tx.Where("expires_at <= ?", now).Delete(&Launch{}).Error; err != nil {
			return err
		}
		if err := tx.Where("expires_at <= ?", now).Delete(&LaunchReceipt{}).Error; err != nil {
			return err
		}
		if err := tx.Create(&launch).Error; err != nil {
			return err
		}
		result.URL = site.RemoteOrigin + "/access/start?" + url.Values{"launch": []string{secret}}.Encode()
		return recordAudit(tx, Audit{ActorID: actor.ID, Action: "launch.start", SiteID: site.ID,
			PersonID: person.ID, GrantID: grant.ID, RequestID: requestID})
	})
	if err != nil {
		// Denials are audited independently of the failed transaction.
		_ = recordAudit(db, Audit{ActorID: actor.ID, Action: "launch.denied", SiteID: siteID, PersonID: personID, RequestID: requestID})
	}
	return result, err
}

type ConsumeInput struct {
	Launch  string `json:"launch"`
	SiteID  string `json:"siteId"`
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
}

func (s Service) Consume(ctx context.Context, authenticatedSite string, input ConsumeInput) (Decision, error) {
	if authenticatedSite != input.SiteID || len(input.Launch) != 43 {
		return Decision{}, ErrDenied
	}
	var decision Decision
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var launch Launch
		now := time.Now().UTC()
		if err := tx.First(&launch, "digest = ? AND expires_at > ?", credentialDigest(input.Launch), now).Error; err != nil {
			return ErrDenied
		}
		site, err := siteByID(lock(tx), input.SiteID)
		if err != nil {
			return ErrDenied
		}
		var grant Grant
		if err := tx.First(&grant, "id = ? AND site_id = ? AND version = ? AND channel = ?",
			launch.GrantID, site.ID, launch.Version, Web).Error; err != nil {
			return ErrDenied
		}
		person, err := personByID(tx, grant.PersonID)
		if err != nil || input.Issuer != person.Issuer || input.Subject != person.Subject {
			return ErrDenied
		}
		actor, err := grantSessionActor(tx, person, launch.SessionID)
		if err != nil {
			return ErrDenied
		}
		if err := grantCurrent(tx, site, person, grant, now); err != nil {
			return err
		}
		if err := grantReady(site, grant, now); err != nil {
			return err
		}
		consumed := tx.Where("digest = ? AND expires_at > ?", launch.Digest, now).Delete(&Launch{})
		if consumed.Error != nil {
			return consumed.Error
		}
		if consumed.RowsAffected != 1 {
			return ErrDenied
		}
		receipt := LaunchReceipt{RequestID: launch.RequestID, GrantID: grant.ID, Version: grant.Version,
			SessionID: launch.SessionID, ExpiresAt: grant.EndsAt}
		if err := tx.Create(&receipt).Error; err != nil {
			return err
		}
		decision = Decision{SiteID: site.ID, TenantID: site.TenantID, PersonID: person.ID,
			GrantID: grant.ID, GrantVersion: grant.Version, WebScope: grant.WebScope, Subject: person.Subject, Issuer: person.Issuer,
			ExpiresAt: grant.EndsAt, RequestID: launch.RequestID}
		return recordAudit(tx, Audit{ActorID: actor.ID, Action: "launch.consume", SiteID: site.ID,
			PersonID: person.ID, GrantID: grant.ID, RequestID: launch.RequestID})
	})
	return decision, err
}

func (s Service) Check(ctx context.Context, authenticatedSite string, expected Decision) error {
	if authenticatedSite != expected.SiteID || !idOK(expected.GrantID) || !idOK(expected.PersonID) || !idOK(expected.RequestID) {
		return ErrDenied
	}
	db := s.DB.WithContext(ctx)
	site, err := siteByID(db, expected.SiteID)
	if err != nil || site.TenantID != expected.TenantID {
		return ErrDenied
	}
	person, err := personByID(db, expected.PersonID)
	if err != nil || expected.Issuer != person.Issuer || expected.Subject != person.Subject {
		return ErrDenied
	}
	now := time.Now()
	var receipt LaunchReceipt
	if err := db.First(&receipt, "request_id = ? AND grant_id = ? AND version = ? AND expires_at > ?",
		expected.RequestID, expected.GrantID, expected.GrantVersion, now.UTC()).Error; err != nil {
		return ErrDenied
	}
	if _, err := grantSessionActor(db, person, receipt.SessionID); err != nil {
		return ErrDenied
	}
	var grant Grant
	if err := db.First(&grant, "id = ? AND site_id = ? AND version = ? AND channel = ?",
		expected.GrantID, site.ID, expected.GrantVersion, Web).Error; err != nil {
		return ErrDenied
	}
	if expected.WebScope != grant.WebScope {
		return ErrDenied
	}
	if err := grantCurrent(db, site, person, grant, now); err != nil {
		return err
	}
	return grantReady(site, grant, now)
}

func (s Service) ChannelSite(ctx context.Context, personID, siteID, channel string) (Site, Grant, error) {
	if channel != Mobile && channel != Notify {
		return Site{}, Grant{}, ErrInvalid
	}
	db := s.DB.WithContext(ctx)
	site, err := siteByID(db, siteID)
	if err != nil {
		return Site{}, Grant{}, ErrDenied
	}
	person, err := personByID(db, personID)
	if err != nil {
		return Site{}, Grant{}, ErrDenied
	}
	var grant Grant
	if err := db.First(&grant, "person_id = ? AND site_id = ? AND channel = ?", personID, siteID, channel).Error; err != nil {
		return Site{}, Grant{}, ErrDenied
	}
	now := time.Now()
	if err := grantCurrent(db, site, person, grant, now); err != nil {
		return Site{}, Grant{}, err
	}
	if err := grantReady(site, grant, now); err != nil {
		return Site{}, Grant{}, err
	}
	return site, grant, nil
}

func (s Service) ChannelSites(ctx context.Context, personID, channel string) ([]MySite, error) {
	if channel != Mobile && channel != Notify && channel != Web {
		return nil, ErrInvalid
	}
	var grants []Grant
	db := s.DB.WithContext(ctx)
	person, err := personByID(db, personID)
	if err != nil {
		return nil, ErrDenied
	}
	if err := db.Where("person_id = ? AND channel = ? AND active = ?", personID, channel, true).Find(&grants).Error; err != nil {
		return nil, err
	}
	items := make([]MySite, 0, len(grants))
	now := time.Now()
	for _, grant := range grants {
		site, err := siteByID(db, grant.SiteID)
		if err != nil {
			return nil, err
		}
		// A scheduled Web grant may be shown in the portal, but launch still checks the actual time.
		checkAt := now
		if channel == Web && grant.StartsAt.After(now) {
			checkAt = grant.StartsAt
		}
		if grantCurrent(db, site, person, grant, checkAt) != nil {
			continue
		}
		var tenant Tenant
		if err := db.First(&tenant, "id = ?", site.TenantID).Error; err != nil {
			return nil, err
		}
		healthy := siteFresh(site, now) && (channel != Web || gatewayFresh(site, now))
		state := "ready"
		if grant.StartsAt.After(now) {
			state = "scheduled"
		} else if !healthy {
			state = "offline"
		} else if channel == Web && grantMappingFailed(site, grant) {
			state = "mapping-error"
		} else if grantReady(site, grant, now) != nil {
			state = "syncing"
		}
		items = append(items, MySite{TenantID: tenant.ID, TenantName: tenant.Name, SiteID: site.ID,
			SiteName: site.Name, State: state, Healthy: healthy, EndsAt: grant.EndsAt})
	}
	return items, nil
}
