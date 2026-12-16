package system

import (
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"time"
)

// IdentityAccount keeps local business IDs stable. Subject is opaque, not a username.
type IdentityAccount struct {
	global.GVA_MODEL
	Issuer  string `json:"issuer" gorm:"size:255;not null;uniqueIndex:identity_subject"`
	Subject string `json:"subject" gorm:"size:191;not null;uniqueIndex:identity_subject"`
	// Zero means this identity has no administrative access.
	AdminBindingKey  *string `json:"-" gorm:"size:64;uniqueIndex"`
	AdminUserID      uint    `json:"adminUserId" gorm:"index"`
	CustomerEmployee bool    `json:"-" gorm:"not null;default:false"`
	LocalNickname    bool    `json:"-" gorm:"not null;default:false"`
	// A removed local account must not be re-created by automatic provisioning.
	AdminDetached bool `json:"-" gorm:"not null;default:false"`
	// A pending local disable must stay closed while Keycloak is unreachable.
	AdminDisablePending bool `json:"-" gorm:"not null;default:false"`
}

// ConsoleAdmission controls administrative access independently of the Keycloak user.
type ConsoleAdmission struct {
	IdentityAccountID uint `gorm:"primaryKey;autoIncrement:false"`
	Active            bool `gorm:"not null"`
	UpdatedAt         time.Time
}

// AuthSession is checked on every request, including across server replicas.
// Sensitive provider tokens are encrypted; refresh credentials are stored only as hashes.
type AuthSession struct {
	AuthenticationACR string     `json:"-" gorm:"size:191"`
	ID                string     `json:"-" gorm:"size:64;primaryKey"`
	IdentityAccountID uint       `json:"-" gorm:"not null;index"`
	Kind              string     `json:"-" gorm:"size:16;not null;index"`
	UserID            uint       `json:"-" gorm:"not null;index"`
	AuthorityID       uint       `json:"-"`
	ProviderSID       string     `json:"-" gorm:"column:provider_sid;size:191;index"`
	ProviderTokens    string     `json:"-" gorm:"type:text"`
	CreatedAt         time.Time  `json:"-"`
	ExpiresAt         time.Time  `json:"-" gorm:"index"`
	RevokedAt         *time.Time `json:"-"`
	IdentityCheckedAt time.Time  `json:"-"`
}

type AuthRefreshGrant struct {
	Digest    string     `json:"-" gorm:"size:64;primaryKey"`
	SessionID string     `json:"-" gorm:"size:64;not null;index"`
	UsedAt    *time.Time `json:"-"`
	ExpiresAt time.Time  `json:"-" gorm:"index"`
}

type OIDCLoginTransaction struct {
	StateHash   string    `json:"-" gorm:"size:64;primaryKey"`
	BrowserHash string    `json:"-" gorm:"size:64"`
	Nonce       string    `json:"-" gorm:"size:128"`
	Verifier    string    `json:"-" gorm:"size:128"`
	ExpiresAt   time.Time `json:"-" gorm:"index"`
}

// OIDCLogoutEvent deduplicates signed logout messages across replicas.
type OIDCLogoutEvent struct {
	Digest    string    `gorm:"size:64;primaryKey"`
	ExpiresAt time.Time `gorm:"index"`
}

type IdentityRateBucket struct {
	ID        string    `gorm:"size:64;primaryKey"`
	Attempts  int       `gorm:"not null"`
	ExpiresAt time.Time `gorm:"index"`
}
