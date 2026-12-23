package sitecontrol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"gorm.io/gorm"
)

func (s Service) AuthenticateSite(r *http.Request, gateway bool) (Site, error) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 {
		return Site{}, ErrDenied
	}
	certificate := r.TLS.PeerCertificates[0]
	now := time.Now()
	if now.Before(certificate.NotBefore) || !now.Before(certificate.NotAfter) {
		return Site{}, ErrDenied
	}
	sum := sha256.Sum256(certificate.Raw)
	kind := "agent"
	if gateway {
		kind = "gateway"
	}
	var entry MachineIdentity
	db := s.DB.WithContext(r.Context())
	err := db.First(&entry, "fingerprint = ? AND kind = ?", hex.EncodeToString(sum[:]), kind).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Site{}, ErrDenied
	}
	if err != nil {
		return Site{}, err
	}
	site, err := siteByID(db, entry.SiteID)
	if err != nil {
		return Site{}, err
	}
	if gateway && site.GatewayFingerprint != entry.Fingerprint || !gateway && site.AgentFingerprint != entry.Fingerprint {
		return Site{}, ErrDenied
	}
	return site, nil
}

func (s Service) Snapshot(ctx context.Context, siteID string) (Snapshot, error) {
	result := Snapshot{People: []SnapshotPerson{}, Grants: []SnapshotGrant{}}
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := siteByID(lock(tx), siteID)
		if err != nil {
			return err
		}
		var tenant Tenant
		if err := tx.First(&tenant, "id = ?", site.TenantID).Error; err != nil {
			return err
		}
		result.SiteID, result.TenantID, result.TenantName, result.Version = site.ID, site.TenantID, tenant.Name, site.Version
		var people []Person
		if err := tx.Where("(tenant_id = ? AND kind = ?) OR id IN (?)", site.TenantID, Employee,
			snapshotEngineerIDs(tx, site.TenantID)).
			Order("id").Find(&people).Error; err != nil {
			return err
		}
		// Only send the approved login name. LocalUsername remains exclusively
		// for a verified binding to a pre-existing account at this site.
		var openings []EmployeeOpening
		if err := tx.Select("id", "issuer", "subject", "username").
			Where("tenant_id = ? AND state = ?", site.TenantID, openingReady).Find(&openings).Error; err != nil {
			return err
		}
		byID := make(map[string]EmployeeOpening, len(openings))
		for _, opening := range openings {
			byID[opening.ID] = opening
		}
		peopleByID := make(map[string]Person, len(people))
		for _, p := range people {
			entry := SnapshotPerson{ID: p.ID, Issuer: p.Issuer, Subject: p.Subject, Name: p.Name, Kind: p.Kind,
				Active: p.Active && !p.PasswordResetPending, LocalUsername: p.LocalUsername, SessionVersion: p.SessionVersion}
			if p.Kind == Engineer {
				profile, err := currentEngineerProfile(tx, p)
				if errors.Is(err, ErrDenied) {
					continue
				} else if err != nil {
					return err
				}
				entry.Username, entry.Name = profile.Username, profile.Name
			} else if opening, found := byID[p.ID]; found && opening.Issuer == p.Issuer && opening.Subject == p.Subject {
				entry.Username = opening.Username
			}
			peopleByID[p.ID] = p
			result.People = append(result.People, entry)
		}
		var grants []Grant
		if err := tx.Where("site_id = ? AND active = ?", site.ID, true).Order("id").Find(&grants).Error; err != nil {
			return err
		}
		for _, g := range grants {
			if person, exists := peopleByID[g.PersonID]; exists && person.Active && !person.PasswordResetPending && !employeeScopeInvalid(site, person, g) {
				result.Grants = append(result.Grants, SnapshotGrant{ID: g.ID, PersonID: g.PersonID, Channel: g.Channel,
					Version: g.Version, StartsAt: g.StartsAt, EndsAt: g.EndsAt, GroupIDs: g.GroupIDs, WebScope: g.WebScope, Active: g.Active})
			}
		}
		return nil
	})
	return result, err
}

func snapshotEngineerIDs(db *gorm.DB, tenantID string) *gorm.DB {
	return db.Model(&CustomerAssignment{}).Select("person_id").Where("tenant_id = ? AND active = ?", tenantID, true)
}

func (s Service) Acknowledge(ctx context.Context, id string, ack Ack) error {
	groups, err := orderedGroups(ack.GroupIDs)
	if err != nil || ack.Version < 1 || len(ack.ReadyGrantIDs) > 2000 || len(ack.FailedPersonIDs) > 2000 {
		return ErrInvalid
	}
	seen := make(map[string]bool, len(ack.ReadyGrantIDs))
	for _, grant := range ack.ReadyGrantIDs {
		if !idOK(grant) || seen[grant] {
			return ErrInvalid
		}
		seen[grant] = true
	}
	failed := make(map[string]bool, len(ack.FailedPersonIDs))
	for _, id := range ack.FailedPersonIDs {
		if !idOK(id) || failed[id] {
			return ErrInvalid
		}
		failed[id] = true
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := siteByID(lock(tx), id)
		if err != nil {
			return err
		}
		if site.Version != ack.Version {
			return ErrConflict
		}
		if len(ack.ReadyGrantIDs) != 0 {
			var count int64
			if err := tx.Model(&Grant{}).Where("id IN ? AND site_id = ? AND site_version <= ? AND active = ?",
				ack.ReadyGrantIDs, id, ack.Version, true).Count(&count).Error; err != nil {
				return err
			}
			if count != int64(len(ack.ReadyGrantIDs)) {
				return ErrInvalid
			}
		}
		if len(ack.FailedPersonIDs) != 0 {
			var count int64
			if err := tx.Model(&Person{}).Where("id IN ? AND active = ? AND ((kind = ? AND tenant_id = ?) OR id IN (?))",
				ack.FailedPersonIDs, true, Employee, site.TenantID, snapshotEngineerIDs(tx, site.TenantID)).
				Count(&count).Error; err != nil {
				return err
			}
			if count != int64(len(ack.FailedPersonIDs)) {
				return ErrInvalid
			}
		}
		site.ObservedAt = time.Now().UTC()
		site.GroupIDs = groups
		site.ReadyGrantIDs = ack.ReadyGrantIDs
		site.FailedPersonIDs = ack.FailedPersonIDs
		site.ReadyVersion = ack.Version
		site.Healthy = ack.Healthy
		site.EmployeeSessionRevocation = ack.EmployeeSessionRevocation
		site.LocalWebScope = ack.LocalWebScope
		return tx.Select("ObservedAt", "GroupIDs", "ReadyGrantIDs", "FailedPersonIDs", "ReadyVersion", "Healthy", "EmployeeSessionRevocation", "LocalWebScope").Updates(&site).Error
	})
}

func (s Service) ReportGatewayHealth(ctx context.Context, siteID, fingerprint string, healthy, localWebScope bool) error {
	result := s.DB.WithContext(ctx).Model(&Site{}).Where("id = ? AND gateway_fingerprint = ?", siteID, fingerprint).
		Updates(map[string]any{"gateway_healthy": healthy, "gateway_observed_at": time.Now().UTC(),
			"gateway_local_web_scope": localWebScope})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrDenied
	}
	return nil
}
