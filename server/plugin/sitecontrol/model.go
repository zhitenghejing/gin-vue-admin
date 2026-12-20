package sitecontrol

import "time"

const (
	Engineer = "engineer"
	Employee = "employee"

	Web    = "web"
	Mobile = "mobile"
	Notify = "notify"

	SiteLocalWebScope = "site-local"
)

type Tenant struct {
	CreatedBy uint   `json:"-" gorm:"not null;default:0;index"`
	ID        string `json:"id" gorm:"size:36;primaryKey"`
	Name      string `json:"name" gorm:"size:255;not null"`
}

func (Tenant) TableName() string { return "site_control_tenants" }

type Site struct {
	ScopeReviewRequired       bool       `json:"scopeReviewRequired" gorm:"not null;default:false"`
	RemoteSSOExported         bool       `json:"remoteSsoExported" gorm:"-"`
	AutoConnect               bool       `json:"autoConnect" gorm:"-"`
	LocalOrigin               string     `json:"localOrigin,omitempty" gorm:"-"`
	VPNSiteID                 string     `json:"vpnSiteId,omitempty" gorm:"-"`
	TunnelAddress             string     `json:"tunnelAddress,omitempty" gorm:"-"`
	AccessExpiresAt           *time.Time `json:"accessExpiresAt,omitempty" gorm:"-"`
	IngressCAExpiresAt        *time.Time `json:"ingressCaExpiresAt,omitempty" gorm:"-"`
	ID                        string     `json:"id" gorm:"size:36;primaryKey"`
	TenantID                  string     `json:"tenantId" gorm:"size:36;not null;uniqueIndex:site_control_primary_site"`
	Name                      string     `json:"name" gorm:"size:255;not null"`
	RemoteOrigin              string     `json:"remoteOrigin" gorm:"size:255;not null;uniqueIndex"`
	Consent                   string     `json:"consent" gorm:"size:1024;not null"`
	AgentFingerprint          string     `json:"agentFingerprint" gorm:"size:64;not null;uniqueIndex"`
	MobileEnabled             bool       `json:"mobileEnabled" gorm:"not null;default:false"`
	NotifyEnabled             bool       `json:"notifyEnabled" gorm:"not null;default:false"`
	GatewayFingerprint        string     `json:"gatewayFingerprint" gorm:"size:64;not null;uniqueIndex"`
	Version                   uint64     `json:"version" gorm:"not null"`
	ReadyVersion              uint64     `json:"readyVersion" gorm:"not null"`
	GroupIDs                  []int64    `json:"groupIds" gorm:"serializer:json;type:text"`
	ApprovedGroupIDs          []int64    `json:"approvedGroupIds" gorm:"serializer:json;type:text"`
	ReadyGrantIDs             []string   `json:"-" gorm:"serializer:json;type:text"`
	FailedPersonIDs           []string   `json:"-" gorm:"serializer:json;type:text"`
	Healthy                   bool       `json:"healthy" gorm:"not null"`
	ObservedAt                time.Time  `json:"observedAt"`
	GatewayHealthy            bool       `json:"gatewayHealthy" gorm:"not null;default:false"`
	GatewayObservedAt         time.Time  `json:"gatewayObservedAt"`
	EmployeeSessionRevocation bool       `json:"employeeSessionRevocation" gorm:"not null;default:false"`
	OIDCReady                 bool       `json:"oidcReady" gorm:"-"`
	LocalWebScope             bool       `json:"-" gorm:"not null;default:false"`
	GatewayLocalWebScope      bool       `json:"-" gorm:"not null;default:false"`
	LocalWebScopeReady        bool       `json:"localWebScopeReady" gorm:"-"`
}

func (Site) TableName() string { return "site_control_sites" }

type MachineIdentity struct {
	Fingerprint string `gorm:"size:64;primaryKey"`
	SiteID      string `gorm:"size:36;not null;index"`
	Kind        string `gorm:"size:8;not null"`
}

func (MachineIdentity) TableName() string { return "site_control_machine_identities" }

type Person struct {
	ID                   string `json:"id" gorm:"size:36;primaryKey"`
	Name                 string `json:"name" gorm:"size:255;not null"`
	Kind                 string `json:"kind" gorm:"size:12;not null"`
	TenantID             string `json:"tenantId" gorm:"size:36;index"`
	Issuer               string `json:"issuer" gorm:"size:255;not null;uniqueIndex:site_control_identity"`
	Subject              string `json:"subject" gorm:"size:191;not null;uniqueIndex:site_control_identity"`
	LocalUsername        string `json:"localUsername" gorm:"size:160"`
	AdminUserID          *uint  `json:"adminUserId" gorm:"uniqueIndex"`
	Active               bool   `json:"active" gorm:"not null"`
	SessionVersion       uint64 `json:"-" gorm:"not null;default:0"`
	PasswordResetPending bool   `json:"passwordResetPending,omitempty" gorm:"not null;default:false"`
}

func (Person) TableName() string { return "site_control_people" }

type legacyAssignment struct {
	PersonID string `json:"personId" gorm:"size:36;primaryKey"`
	SiteID   string `json:"siteId" gorm:"size:36;primaryKey;index"`
	Active   bool   `json:"active" gorm:"not null"`
}

func (legacyAssignment) TableName() string { return "site_control_assignments" }

type CustomerAssignment struct {
	TenantID    string `json:"tenantId" gorm:"size:36;primaryKey"`
	AdminUserID uint   `json:"adminUserId" gorm:"primaryKey;autoIncrement:false;index"`
	PersonID    string `json:"personId" gorm:"size:36;not null;index"`
	Active      bool   `json:"active" gorm:"not null"`
}

func (CustomerAssignment) TableName() string { return "site_control_customer_assignments" }

type Grant struct {
	AccessState   string    `json:"accessState" gorm:"-"`
	ID            string    `json:"id" gorm:"size:36;primaryKey"`
	PersonID      string    `json:"personId" gorm:"size:36;not null;uniqueIndex:site_control_grant_scope"`
	SiteID        string    `json:"siteId" gorm:"size:36;not null;uniqueIndex:site_control_grant_scope;index"`
	TenantID      string    `json:"tenantId" gorm:"size:36;not null"`
	Channel       string    `json:"channel" gorm:"size:8;not null;uniqueIndex:site_control_grant_scope"`
	Version       uint64    `json:"version" gorm:"not null"`
	SiteVersion   uint64    `json:"-" gorm:"not null"`
	StartsAt      time.Time `json:"startsAt" gorm:"not null"`
	EndsAt        time.Time `json:"endsAt" gorm:"not null"`
	GroupIDs      []int64   `json:"groupIds" gorm:"serializer:json;type:text"`
	WebScope      string    `json:"webScope,omitempty" gorm:"size:16;not null;default:''"`
	Consent       string    `json:"consent" gorm:"size:1024;not null"`
	Active        bool      `json:"active" gorm:"not null"`
	ActorID       uint      `json:"actorId" gorm:"not null"`
	Synced        bool      `json:"synced" gorm:"-"`
	MappingFailed bool      `json:"mappingFailed,omitempty" gorm:"-"`
}

func (Grant) TableName() string { return "site_control_grants" }

type GrantRevision struct {
	GrantID  string    `json:"grantId" gorm:"size:36;primaryKey"`
	Version  uint64    `json:"version" gorm:"primaryKey;autoIncrement:false"`
	StartsAt time.Time `json:"startsAt"`
	EndsAt   time.Time `json:"endsAt"`
	GroupIDs []int64   `json:"groupIds" gorm:"serializer:json;type:text"`
	WebScope string    `json:"webScope,omitempty" gorm:"size:16;not null;default:''"`
	Consent  string    `json:"consent" gorm:"size:1024"`
	Active   bool      `json:"active"`
	ActorID  uint      `json:"actorId"`
	At       time.Time `json:"at"`
}

func (GrantRevision) TableName() string { return "site_control_grant_revisions" }

type Launch struct {
	Digest    string    `gorm:"size:64;primaryKey"`
	RequestID string    `gorm:"size:36;not null"`
	GrantID   string    `gorm:"size:36;not null;index"`
	Version   uint64    `gorm:"not null"`
	SessionID string    `gorm:"size:64;not null"`
	ExpiresAt time.Time `gorm:"not null;index"`
}

func (Launch) TableName() string { return "site_control_launches" }

type LaunchReceipt struct {
	RequestID string    `gorm:"size:36;primaryKey"`
	GrantID   string    `gorm:"size:36;not null"`
	Version   uint64    `gorm:"not null"`
	SessionID string    `gorm:"size:64;not null"`
	ExpiresAt time.Time `gorm:"not null;index"`
}

func (LaunchReceipt) TableName() string { return "site_control_launch_receipts" }

type Audit struct {
	ID        string    `json:"id" gorm:"size:36;primaryKey"`
	At        time.Time `json:"at" gorm:"not null;index"`
	ActorID   uint      `json:"actorId"`
	Action    string    `json:"action" gorm:"size:32;not null;index"`
	TenantID  string    `json:"tenantId" gorm:"size:36;index"`
	SiteID    string    `json:"siteId" gorm:"size:36;index"`
	PersonID  string    `json:"personId" gorm:"size:36;index"`
	GrantID   string    `json:"grantId" gorm:"size:36;index"`
	RequestID string    `json:"requestId" gorm:"size:36;index"`
}

func (Audit) TableName() string { return "site_control_audit" }

type SnapshotPerson struct {
	ID             string `json:"id"`
	Issuer         string `json:"issuer"`
	Subject        string `json:"subject"`
	Name           string `json:"name"`
	Username       string `json:"username,omitempty"`
	Kind           string `json:"kind"`
	Active         bool   `json:"active"`
	LocalUsername  string `json:"localUsername,omitempty"`
	SessionVersion uint64 `json:"sessionVersion,omitempty"`
}

type SnapshotGrant struct {
	ID       string    `json:"id"`
	PersonID string    `json:"personId"`
	Channel  string    `json:"channel"`
	Version  uint64    `json:"version"`
	StartsAt time.Time `json:"startsAt"`
	EndsAt   time.Time `json:"endsAt"`
	GroupIDs []int64   `json:"groupIds"`
	WebScope string    `json:"webScope,omitempty"`
	Active   bool      `json:"active"`
}

type Snapshot struct {
	SiteID     string           `json:"siteId"`
	TenantID   string           `json:"tenantId"`
	TenantName string           `json:"tenantName"`
	Version    uint64           `json:"version"`
	People     []SnapshotPerson `json:"people"`
	Grants     []SnapshotGrant  `json:"grants"`
}

type Ack struct {
	Version                   uint64   `json:"version"`
	GroupIDs                  []int64  `json:"groupIds"`
	Healthy                   bool     `json:"healthy"`
	ReadyGrantIDs             []string `json:"readyGrantIds"`
	FailedPersonIDs           []string `json:"failedPersonIds"`
	EmployeeSessionRevocation bool     `json:"employeeSessionRevocation,omitempty"`
	LocalWebScope             bool     `json:"localWebScope,omitempty"`
}

type Decision struct {
	SiteID       string    `json:"siteId"`
	TenantID     string    `json:"tenantId"`
	PersonID     string    `json:"personId"`
	GrantID      string    `json:"grantId"`
	GrantVersion uint64    `json:"grantVersion"`
	WebScope     string    `json:"webScope,omitempty"`
	Issuer       string    `json:"issuer"`
	Subject      string    `json:"subject"`
	ExpiresAt    time.Time `json:"expiresAt"`
	RequestID    string    `json:"requestId"`
}
