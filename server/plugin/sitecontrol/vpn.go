package sitecontrol

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type vpnEnrollment struct {
	SiteID        string `gorm:"size:36;primaryKey"`
	CodeDigest    string `gorm:"size:64;not null;uniqueIndex"`
	CodeExpiresAt time.Time
	RenewalDigest string `gorm:"size:64;not null;uniqueIndex"`
	PublicKeyHash string `gorm:"size:64"`
	Certificate   string `gorm:"type:text"`
	ExpiresAt     time.Time
}

func (vpnEnrollment) TableName() string { return "site_control_vpn_enrollments" }

type vpnCode struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type vpnStatus struct {
	EnrollmentOrigin     string     `json:"enrollmentOrigin,omitempty"`
	Endpoint             string     `json:"endpoint,omitempty"`
	PrivateEndpoint      bool       `json:"privateEndpoint,omitempty"`
	ControlTarget        string     `json:"controlTarget,omitempty"`
	IssuerTarget         string     `json:"issuerTarget,omitempty"`
	Issuer               string     `json:"issuer,omitempty"`
	IngressCAFingerprint string     `json:"ingressCaFingerprint,omitempty"`
	IngressCAExpiresAt   *time.Time `json:"ingressCaExpiresAt,omitempty"`
	AutoConnect          bool       `json:"autoConnect"`
	AccessExpiresAt      *time.Time `json:"accessExpiresAt,omitempty"`
	CodeExpiresAt        *time.Time `json:"codeExpiresAt,omitempty"`
	Available            bool       `json:"available"`
	Enrolled             bool       `json:"enrolled"`
	ExpiresAt            *time.Time `json:"expiresAt,omitempty"`
	Healthy              bool       `json:"healthy"`
	GatewayHealthy       bool       `json:"gatewayHealthy"`
}

type vpnProfile struct {
	SiteAccess     *siteAccessProfile `json:"siteAccess,omitempty"`
	SiteID         string             `json:"siteId"`
	CustomerName   string             `json:"customerName,omitempty"`
	RemoteHost     string             `json:"remoteHost"`
	RemotePort     int                `json:"remotePort"`
	Protocol       string             `json:"protocol"`
	ServerName     string             `json:"serverName"`
	TunnelAddress  string             `json:"tunnelAddress"`
	CAPEM          string             `json:"caPem"`
	CertificatePEM string             `json:"certificatePem"`
	ExpiresAt      time.Time          `json:"expiresAt"`
	RenewalToken   string             `json:"renewalToken,omitempty"`
	TLSCryptKey    string             `json:"tlsCryptKey,omitempty"`
}

func (c *vpnConfig) profile(row vpnEnrollment, address, customerName string) vpnProfile {
	return vpnProfile{
		SiteID: row.SiteID, CustomerName: customerName, RemoteHost: c.RemoteHost, RemotePort: c.RemotePort, Protocol: c.Protocol,
		ServerName: c.ServerName, TunnelAddress: address, CAPEM: c.caPEM,
		CertificatePEM: row.Certificate, ExpiresAt: row.ExpiresAt, TLSCryptKey: c.tlsKey,
	}
}

func vpnCustomer(db *gorm.DB, siteID string, managed bool) (Tenant, error) {
	db = db.Session(&gorm.Session{})
	var tenantID string
	if managed {
		var site vpnManagedSite
		if err := db.Select("tenant_id").First(&site, "id = ?", siteID).Error; err != nil {
			return Tenant{}, err
		}
		tenantID = site.TenantID
	} else {
		site, err := siteByID(db, siteID)
		if err != nil {
			return Tenant{}, err
		}
		tenantID = site.TenantID
	}
	if tenantID == "" {
		return Tenant{}, nil
	}
	var tenant Tenant
	err := db.First(&tenant, "id = ?", tenantID).Error
	return tenant, err
}

func (s Service) vpnStatus(ctx context.Context, cfg *vpnConfig, siteID string) (vpnStatus, error) {
	if !idOK(siteID) {
		return vpnStatus{}, ErrInvalid
	}
	db := s.DB.WithContext(ctx)
	address, managed, err := cfg.address(db, siteID)
	if err != nil {
		return vpnStatus{}, err
	}
	now := time.Now().UTC()
	out := vpnStatus{Available: address != ""}
	if managed {
		var install siteInstallation
		if err := db.Select("site_id", "expires_at", "root_fingerprint", "root_expires_at").Where("vpn_id = ? AND address = ?", siteID, address).Limit(1).Find(&install).Error; err != nil {
			return vpnStatus{}, err
		}
		if install.SiteID != "" {
			out.AutoConnect = true
			out.Issuer = s.Issuer
			out.Endpoint = net.JoinHostPort(cfg.RemoteHost, strconv.Itoa(cfg.RemotePort)) + "/" + cfg.Protocol
			ip, _ := netip.ParseAddr(cfg.RemoteHost)
			out.PrivateEndpoint = ip.IsPrivate() || ip.IsLoopback()
			if a := s.automation; a != nil {
				out.EnrollmentOrigin = a.enrollmentOrigin
				_, out.ControlTarget, out.IssuerTarget = a.bridgeTargets()
			}
			if !install.RootExpiresAt.IsZero() {
				out.IngressCAExpiresAt = &install.RootExpiresAt
				out.IngressCAFingerprint = install.RootFingerprint
			}
			if !install.ExpiresAt.IsZero() {
				out.AccessExpiresAt = &install.ExpiresAt
			}
			out.Available = out.Available && out.EnrollmentOrigin != ""
			site, err := siteByID(db, install.SiteID)
			if err != nil {
				return vpnStatus{}, err
			}
			out.Healthy, out.GatewayHealthy = siteFresh(site, now), gatewayFresh(site, now)
		}
	} else {
		site, err := siteByID(db, siteID)
		if err != nil {
			return vpnStatus{}, err
		}
		out.Healthy, out.GatewayHealthy = siteFresh(site, now), gatewayFresh(site, now)
	}
	if !out.Available {
		return out, nil
	}
	var row vpnEnrollment
	err = db.First(&row, "site_id = ?", siteID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return out, nil
	}
	if err == nil && row.CodeDigest != siteID && row.CodeExpiresAt.After(now) {
		out.CodeExpiresAt = &row.CodeExpiresAt
	}
	if err == nil && row.Certificate != "" {
		out.ExpiresAt = &row.ExpiresAt
		out.Enrolled = now.Before(row.ExpiresAt)
	}
	return out, err
}

func (s Service) issueVPNCode(ctx context.Context, cfg *vpnConfig, actor uint, siteID string) (vpnCode, error) {
	if !idOK(siteID) {
		return vpnCode{}, ErrInvalid
	}
	if cfg == nil {
		return vpnCode{}, ErrUnavailable
	}
	defer cfg.lockManagedSites()()
	code, err := credentialSecret()
	if err != nil {
		return vpnCode{}, err
	}
	now := time.Now().UTC()
	expires := now.Add(vpnCodeLifetime)
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		address, managed, err := cfg.address(tx, siteID)
		if err != nil {
			return err
		}
		if address == "" {
			return ErrUnavailable
		}
		customer, err := vpnCustomer(lock(tx), siteID, managed)
		if err != nil {
			return err
		}
		installation, _, err := s.installation(tx, siteID, address, customer.ID)
		if err != nil {
			return err
		}
		if installation.SiteID != "" {
			a := s.automation
			if a == nil || !a.issuer.available() {
				return errAutoDisabled
			}
			if a.enrollmentOrigin == "" {
				return errSiteEnrollmentOrigin
			}
			// Encode only the HTTPS bootstrap origin. Keys, customer identity
			// and tunnel settings are released only on authenticated exchange.
			code += ".v2." + base64.RawURLEncoding.EncodeToString([]byte(a.enrollmentOrigin))
		} else if customer.Name != "" {
			code += "." + base64.RawURLEncoding.EncodeToString([]byte(customer.Name))
		}
		if managed {
			if err := cfg.managed.ensure(siteID, address); err != nil {
				return err
			}
		}
		// A site ID cannot match a credential digest. Using it as the inactive
		// value keeps each unique key usable on databases with a single NULL.
		row := vpnEnrollment{SiteID: siteID, CodeDigest: credentialDigest(code), CodeExpiresAt: expires, RenewalDigest: siteID, ExpiresAt: now}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "site_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"code_digest", "code_expires_at"}),
		}).Create(&row).Error; err != nil {
			return err
		}
		return recordAudit(tx, Audit{ActorID: actor, SiteID: siteID, Action: "vpn.code.issue"})
	})
	if err != nil {
		return vpnCode{}, err
	}
	return vpnCode{Code: code, ExpiresAt: expires}, nil
}

func vpnCredential(raw string) (string, error) {
	if len(raw) != base64.RawURLEncoding.EncodedLen(32) {
		return "", ErrDenied
	}
	if _, err := base64.RawURLEncoding.Strict().DecodeString(raw); err != nil {
		return "", ErrDenied
	}
	return credentialDigest(raw), nil
}

func vpnClientKey(csrPEM string) (*ecdsa.PublicKey, string, error) {
	block, rest := pem.Decode([]byte(csrPEM))
	if block == nil || block.Type != "CERTIFICATE REQUEST" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, "", ErrInvalid
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, "", ErrInvalid
	}
	publicKey, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || publicKey.Curve != elliptic.P256() || csr.CheckSignature() != nil {
		return nil, "", ErrInvalid
	}
	fingerprint := sha256.Sum256(csr.RawSubjectPublicKeyInfo)
	return publicKey, hex.EncodeToString(fingerprint[:]), nil
}

func (s Service) enrollVPN(ctx context.Context, cfg *vpnConfig, code, expectedSiteID, csrPEM string, access ...InstallationCSRs) (vpnProfile, error) {
	if expectedSiteID != "" && !idOK(expectedSiteID) {
		return vpnProfile{}, ErrInvalid
	}
	secret, suffix, hasSuffix := strings.Cut(code, ".")
	digest, err := vpnCredential(secret)
	if err != nil || len(code) > 2048 {
		return vpnProfile{}, ErrDenied
	}
	// Bind both the original VPN-only customer suffix and the v2 origin.
	// A configured origin change also invalidates outstanding v2 codes.
	if encoded, v2 := strings.CutPrefix(suffix, "v2."); v2 {
		if a := s.automation; a == nil || a.enrollmentOrigin == "" || encoded != base64.RawURLEncoding.EncodeToString([]byte(a.enrollmentOrigin)) {
			return vpnProfile{}, ErrDenied
		}
	}
	if hasSuffix {
		digest = credentialDigest(code)
	}
	defer cfg.lockManagedSites()()
	now := time.Now().UTC()
	var out vpnProfile
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row vpnEnrollment
		err := lock(tx).First(&row, "code_digest = ? AND code_expires_at > ?", digest, now).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrDenied
		}
		if err != nil {
			return err
		}
		address, managed, err := cfg.address(tx, row.SiteID)
		if err != nil {
			return err
		}
		if address == "" || !now.Before(row.CodeExpiresAt) || expectedSiteID != "" && expectedSiteID != row.SiteID {
			return ErrDenied
		}
		publicKey, hash, err := vpnClientKey(csrPEM)
		if err != nil {
			return err
		}
		customer, err := vpnCustomer(tx, row.SiteID, managed)
		if err != nil {
			return err
		}
		if managed {
			if err := cfg.managed.ensure(row.SiteID, address); err != nil {
				return err
			}
		}
		cert, err := cfg.sign(row.SiteID, publicKey, now)
		if err != nil {
			return err
		}
		renewal, err := credentialSecret()
		if err != nil {
			return err
		}
		updated := tx.Model(&vpnEnrollment{}).Where("site_id = ? AND code_digest = ? AND code_expires_at > ?", row.SiteID, digest, now).
			Updates(map[string]any{"code_digest": row.SiteID, "code_expires_at": now,
				"renewal_digest": credentialDigest(renewal), "public_key_hash": hash, "certificate": cert.pem, "expires_at": cert.expiresAt})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return ErrDenied
		}
		row.Certificate, row.ExpiresAt = cert.pem, cert.expiresAt
		out = cfg.profile(row, address, customer.Name)
		out.RenewalToken = renewal
		if err := s.attachSiteAccess(tx, &out, customer.ID, hash, access, false, now); err != nil {
			return err
		}
		return recordAudit(tx, Audit{SiteID: row.SiteID, Action: "vpn.enroll", RequestID: cert.serial})
	})
	if err != nil {
		return vpnProfile{}, err
	}
	return out, nil
}

func (s Service) renewVPN(ctx context.Context, cfg *vpnConfig, token, csrPEM string, access ...InstallationCSRs) (vpnProfile, error) {
	digest, err := vpnCredential(token)
	if err != nil {
		return vpnProfile{}, err
	}
	defer cfg.lockManagedSites()()
	now := time.Now().UTC()
	var out vpnProfile
	err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row vpnEnrollment
		err := lock(tx).First(&row, "renewal_digest = ? AND expires_at > ?", digest, now).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrDenied
		}
		if err != nil {
			return err
		}
		address, managed, err := cfg.address(tx, row.SiteID)
		if err != nil {
			return err
		}
		if address == "" || !now.Before(row.ExpiresAt) {
			return ErrDenied
		}
		publicKey, hash, err := vpnClientKey(csrPEM)
		if err != nil {
			return err
		}
		if hash != row.PublicKeyHash {
			return ErrDenied
		}
		customer, err := vpnCustomer(tx, row.SiteID, managed)
		if err != nil {
			return err
		}
		if managed {
			if err := cfg.managed.ensure(row.SiteID, address); err != nil {
				return err
			}
		}
		if row.ExpiresAt.Sub(now) > vpnRenewWindow && cfg.signed(row.Certificate) {
			out = cfg.profile(row, address, customer.Name)
			return s.attachSiteAccess(tx, &out, customer.ID, hash, access, true, now)
		}
		cert, err := cfg.sign(row.SiteID, publicKey, now)
		if err != nil {
			return err
		}
		updated := tx.Model(&vpnEnrollment{}).Where("site_id = ? AND renewal_digest = ? AND expires_at = ?", row.SiteID, digest, row.ExpiresAt).
			Updates(map[string]any{"certificate": cert.pem, "expires_at": cert.expiresAt})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return ErrConflict
		}
		row.Certificate, row.ExpiresAt = cert.pem, cert.expiresAt
		out = cfg.profile(row, address, customer.Name)
		if err := s.attachSiteAccess(tx, &out, customer.ID, hash, access, true, now); err != nil {
			return err
		}
		return recordAudit(tx, Audit{SiteID: row.SiteID, Action: "vpn.renew", RequestID: cert.serial})
	})
	if err != nil {
		return vpnProfile{}, err
	}
	return out, nil
}
