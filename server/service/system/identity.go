package system

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/config"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	request "github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	result "github.com/flipped-aurora/gin-vue-admin/server/model/system/response"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const identityAdmin = "admin"

const (
	ConsoleIdleTimeout = 30 * time.Minute
	consoleLifetime    = 8 * time.Hour
)

type IdentityService struct{}

var identityRuntimeCache struct {
	sync.Mutex
	runtime *identityRuntime
}

type identityRuntime struct {
	db                     *gorm.DB
	cfg                    config.Identity
	jwt                    config.JWT
	http                   *http.Client
	directory              identityDirectory
	providerState          *identityProviderState
	refreshSessionProvider func(context.Context, *model.AuthSession) error
}

func (*IdentityService) Runtime() (*identityRuntime, error) {
	cfg := global.GVA_CONFIG.Identity.WithEnvironment()
	if err := cfg.Validate(global.GVA_CONFIG.JWT.SigningKey); err != nil {
		return nil, err
	}
	if global.GVA_DB == nil {
		return nil, ErrIdentityUnavailable
	}
	identityRuntimeCache.Lock()
	defer identityRuntimeCache.Unlock()
	r := identityRuntimeCache.runtime
	if r == nil || r.cfg != cfg || r.db != global.GVA_DB || r.jwt != global.GVA_CONFIG.JWT {
		client, err := IdentityHTTPClient(os.Getenv("GVA_IDENTITY_HTTP_PROXY"))
		if err != nil {
			return nil, err
		}
		r = &identityRuntime{db: global.GVA_DB, cfg: cfg, jwt: global.GVA_CONFIG.JWT, http: client, providerState: &identityProviderState{}}
		r.directory = &keycloakDirectory{cfg: cfg, client: client}
		identityRuntimeCache.runtime = r
	}
	return r, nil
}

// IdentityHTTPClient uses the optional developer relay only for identity traffic. It keeps TLS
// certificate verification enabled and must listen on explicit IPv4 loopback.
func IdentityHTTPClient(proxy string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return nil, errors.New("身份开发代理必须是显式的回环 HTTP 端口")
		}
		port, err := strconv.Atoi(u.Port())
		if err != nil || port < 1024 || port > 65535 {
			return nil, errors.New("身份开发代理端口无效")
		}
		transport.Proxy = http.ProxyURL(u)
	}
	return &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

func secret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func digest(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }
func (r *identityRuntime) seal(value any) (string, error) {
	key, err := base64.StdEncoding.DecodeString(r.cfg.EncryptionKey)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, data, []byte(r.cfg.Issuer))), nil
}
func (r *identityRuntime) unseal(value string, target any) error {
	key, err := base64.StdEncoding.DecodeString(r.cfg.EncryptionKey)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(data) < gcm.NonceSize() {
		return ErrIdentityDenied
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], []byte(r.cfg.Issuer))
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, target)
}

func (r *identityRuntime) account(ctx context.Context, subject string) (model.IdentityAccount, error) {
	account := model.IdentityAccount{Issuer: r.cfg.Issuer, Subject: subject}
	err := r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&account).Error
	if err == nil {
		err = r.db.WithContext(ctx).Where("issuer = ? AND subject = ?", r.cfg.Issuer, subject).First(&account).Error
	}
	return account, err
}

// BindAdmin is deliberately explicit: matching usernames/emails cannot grant admin access.
func (r *identityRuntime) BindAdmin(ctx context.Context, userID uint, subject string) error {
	if subject == "" || len(subject) > 191 {
		return ErrIdentityDenied
	}
	remote, err := r.directory.User(ctx, subject)
	if err != nil {
		return err
	}
	if _, customer := remote.Attributes[customerBusinessIDAttribute]; customer {
		return ErrIdentityDenied
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.SysUser
		if err := tx.First(&user, userID).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&model.IdentityAccount{}).Where("admin_user_id = ? AND NOT (issuer = ? AND subject = ?)", userID, r.cfg.Issuer, subject).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return errors.New("后台账号已绑定其他身份")
		}
		account := model.IdentityAccount{Issuer: r.cfg.Issuer, Subject: subject}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&account).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&account, "issuer = ? AND subject = ?", r.cfg.Issuer, subject).Error; err != nil {
			return err
		}
		if account.CustomerEmployee {
			return ErrIdentityDenied
		}
		if err := companyIdentityNotInCustomerRoster(tx, r.cfg.Issuer, subject); err != nil {
			return err
		}
		if account.AdminUserID != 0 && account.AdminUserID != userID {
			return errors.New("身份已绑定其他后台账号")
		}
		key := strconv.FormatUint(uint64(userID), 10)
		updated := tx.Model(&account).Where("customer_employee = ? AND (admin_user_id = 0 OR admin_user_id = ?)", false, userID).
			Updates(map[string]any{"admin_user_id": userID, "admin_binding_key": key, "admin_detached": false})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return ErrIdentityDenied
		}
		return nil
	})
}

func (r *identityRuntime) newSession(ctx context.Context, session model.AuthSession, user any) (result.IdentityLogin, error) {
	session.ID = uuid.NewString()
	session.CreatedAt = time.Now()
	session.IdentityCheckedAt = session.CreatedAt
	session.ExpiresAt = session.CreatedAt.Add(ConsoleIdleTimeout)
	refresh := secret()
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&session).Error; err != nil {
			return err
		}
		return tx.Create(&model.AuthRefreshGrant{Digest: digest(refresh), SessionID: session.ID, ExpiresAt: session.ExpiresAt}).Error
	})
	if err != nil {
		return result.IdentityLogin{}, err
	}
	return r.issue(session, user, refresh)
}

func (r *identityRuntime) issue(session model.AuthSession, user any, refresh string) (result.IdentityLogin, error) {
	now := time.Now()
	expiry := now.Add(5 * time.Minute)
	aud := "platform-admin"
	key := r.jwt.SigningKey
	claims := request.CustomClaims{SessionID: session.ID, PrincipalType: identityAdmin, TokenUse: "access"}
	u, ok := user.(model.SysUser)
	if !ok || session.Kind != identityAdmin {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	claims.BaseClaims = request.BaseClaims{UUID: u.UUID, ID: u.ID, Username: u.Username, NickName: u.NickName, AuthorityId: session.AuthorityID}
	if expiry.After(session.ExpiresAt) {
		expiry = session.ExpiresAt
	}
	claims.RegisteredClaims = jwt.RegisteredClaims{Issuer: r.jwt.Issuer, Subject: strconv.FormatUint(uint64(session.UserID), 10), Audience: jwt.ClaimStrings{aud}, ID: uuid.NewString(), IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now.Add(-5 * time.Second)), ExpiresAt: jwt.NewNumericDate(expiry)}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(key))
	return result.IdentityLogin{
		Token: token, RefreshToken: refresh, ExpiresAt: expiry.UnixMilli(), User: user,
		SessionID: session.ID, IdleRemainingMS: session.ExpiresAt.Sub(now).Milliseconds(),
		SessionRemainingMS: session.CreatedAt.Add(consoleLifetime).Sub(now).Milliseconds(),
	}, err
}

func (r *identityRuntime) localUser(ctx context.Context, session model.AuthSession) (any, error) {
	if session.Kind == identityAdmin {
		if r.cfg.ConsoleMFAACR != "" && session.AuthenticationACR != r.cfg.ConsoleMFAACR {
			return nil, ErrIdentityDenied
		}
		if r.cfg.RequireCompanyAdmission {
			if err := r.checkConsoleAdmission(ctx, session.IdentityAccountID); err != nil {
				return nil, err
			}
		}
		var u model.SysUser
		if err := r.db.WithContext(ctx).Preload("Authority").Preload("Authorities").First(&u, session.UserID).Error; err != nil {
			return nil, err
		}
		if u.Enable != 1 {
			return nil, ErrIdentityDenied
		}
		allowed := false
		for _, a := range u.Authorities {
			if a.AuthorityId == session.AuthorityID {
				u.Authority = a
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, ErrIdentityDenied
		}
		u.AuthorityId = session.AuthorityID
		MenuServiceApp.UserAuthorityDefaultRouterWithDB(r.db, &u)
		return u, nil
	}
	return nil, ErrIdentityDenied
}

func (r *identityRuntime) checkIdentity(ctx context.Context, session *model.AuthSession, force bool) error {
	if !force && time.Since(session.IdentityCheckedAt) < time.Minute {
		return nil
	}
	var account model.IdentityAccount
	if err := r.db.WithContext(ctx).First(&account, session.IdentityAccountID).Error; err != nil {
		return err
	}
	if account.Issuer != r.cfg.Issuer {
		return ErrIdentityDenied
	}
	remote, remoteErr := r.directory.User(ctx, account.Subject)
	if err := remoteErr; err != nil {
		if errors.Is(err, ErrIdentityDenied) {
			if remote.ID == account.Subject {
				_ = r.syncIdentityProfile(ctx, account, remote)
			}
			now := time.Now()
			r.db.WithContext(ctx).Model(&model.AuthSession{}).Where("identity_account_id = ?", account.ID).Update("revoked_at", now)
		}
		return err
	}
	if account.AdminUserID != session.UserID {
		return ErrIdentityDenied
	}
	if err := r.syncIdentityProfile(ctx, account, remote); err != nil {
		return err
	}
	session.IdentityCheckedAt = time.Now()
	return r.db.WithContext(ctx).Model(session).Update("identity_checked_at", session.IdentityCheckedAt).Error
}

func (r *identityRuntime) Validate(ctx context.Context, token, kind string) (*request.CustomClaims, any, error) {
	if kind != identityAdmin {
		return nil, nil, ErrIdentityDenied
	}
	key, aud := r.jwt.SigningKey, "platform-admin"
	claims := new(request.CustomClaims)
	_, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return []byte(key), nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(r.jwt.Issuer), jwt.WithAudience(aud), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if err != nil || claims.SessionID == "" || claims.PrincipalType != kind || claims.TokenUse != "access" {
		return nil, nil, ErrIdentityDenied
	}
	var session model.AuthSession
	if err = r.db.WithContext(ctx).First(&session, "id = ?", claims.SessionID).Error; err != nil {
		return nil, nil, ErrIdentityDenied
	}
	if session.Kind != kind || session.UserID != claims.BaseClaims.ID || session.RevokedAt != nil || !time.Now().Before(session.ExpiresAt) || claims.Subject != strconv.FormatUint(uint64(session.UserID), 10) || claims.AuthorityId != session.AuthorityID {
		return nil, nil, ErrIdentityDenied
	}
	if err = r.checkIdentity(ctx, &session, false); err != nil {
		return nil, nil, err
	}
	user, err := r.localUser(ctx, session)
	if err != nil {
		return nil, nil, ErrIdentityDenied
	}
	return claims, user, nil
}

func (r *identityRuntime) Revoke(ctx context.Context, sid string) error {
	return r.db.WithContext(ctx).Model(&model.AuthSession{}).Where("id = ? AND revoked_at IS NULL", sid).Update("revoked_at", time.Now()).Error
}
func (r *identityRuntime) ActivateRole(ctx context.Context, sid string, role uint) error {
	return r.db.WithContext(ctx).Model(&model.AuthSession{}).Where("id = ? AND kind = ? AND revoked_at IS NULL", sid, identityAdmin).Update("authority_id", role).Error
}

func (r *identityRuntime) Refresh(ctx context.Context, refresh, kind string) (result.IdentityLogin, error) {
	return r.RefreshSession(ctx, refresh, kind, "", nil)
}

// Passive token rotation (including polling) must keep the same session deadline.
// A delayed activity report carries elapsed time, never a client-supplied expiry.
func consoleDeadline(session model.AuthSession, now time.Time, activityAge *time.Duration) time.Time {
	deadline := session.ExpiresAt
	if limit := now.Add(ConsoleIdleTimeout); deadline.After(limit) {
		// Existing sessions issued before idle tracking had an eight-hour expiry.
		deadline = limit
	}
	if activityAge != nil {
		if candidate := now.Add(ConsoleIdleTimeout - *activityAge); candidate.After(deadline) {
			deadline = candidate
		}
	}
	if absolute := session.CreatedAt.Add(consoleLifetime); deadline.After(absolute) {
		return absolute
	}
	return deadline
}

func (r *identityRuntime) RefreshSession(ctx context.Context, refresh, kind, sessionID string, activityAge *time.Duration) (result.IdentityLogin, error) {
	if activityAge != nil && (sessionID == "" || *activityAge < 0 || *activityAge >= ConsoleIdleTimeout) {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	if refresh == "" || len(refresh) > 256 {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	var out result.IdentityLogin
	var replaySID string
	var deniedAccount uint
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var grant model.AuthRefreshGrant
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&grant, "digest = ?", digest(refresh)).Error; err != nil {
			return ErrIdentityDenied
		}
		var session model.AuthSession
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&session, "id = ?", grant.SessionID).Error; err != nil {
			return ErrIdentityDenied
		}
		if session.Kind != kind {
			return ErrIdentityDenied
		}
		if sessionID != "" && sessionID != session.ID {
			// Another tab signed in again. Leave its shared cookie untouched.
			return ErrIdentityRefreshBusy
		}
		if grant.UsedAt != nil {
			if time.Since(*grant.UsedAt) < 5*time.Second {
				return ErrIdentityRefreshBusy
			}
			replaySID = session.ID
			return ErrIdentityDenied
		}
		received := time.Now()
		if session.RevokedAt != nil || !received.Before(session.ExpiresAt) || !received.Before(grant.ExpiresAt) || !received.Before(session.CreatedAt.Add(consoleLifetime)) {
			return ErrIdentityDenied
		}
		deadline := consoleDeadline(session, received, activityAge)
		// Use the same transaction so account checks cannot escape to another DB connection.
		inner := *r
		inner.db = tx
		if err := inner.checkIdentity(ctx, &session, true); err != nil {
			if errors.Is(err, ErrIdentityDenied) {
				deniedAccount = session.IdentityAccountID
			}
			return err
		}
		if kind == identityAdmin {
			refreshProvider := inner.refreshProvider
			if inner.refreshSessionProvider != nil {
				refreshProvider = inner.refreshSessionProvider
			}
			if err := refreshProvider(ctx, &session); err != nil {
				if errors.Is(err, ErrIdentityDenied) {
					replaySID = session.ID
				}
				return err
			}
		}
		user, err := inner.localUser(ctx, session)
		if err != nil {
			return ErrIdentityDenied
		}
		now := time.Now()
		if !now.Before(deadline) {
			return ErrIdentityDenied
		}
		if !session.ExpiresAt.Equal(deadline) {
			if err := tx.Model(&session).Update("expires_at", deadline).Error; err != nil {
				return err
			}
			session.ExpiresAt = deadline
		}
		updated := tx.Model(&model.AuthRefreshGrant{}).Where("digest = ? AND used_at IS NULL", grant.Digest).Update("used_at", now)
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			replaySID = session.ID
			return ErrIdentityDenied
		}
		next := secret()
		if err := tx.Create(&model.AuthRefreshGrant{Digest: digest(next), SessionID: session.ID, ExpiresAt: session.ExpiresAt}).Error; err != nil {
			return err
		}
		out, err = inner.issue(session, user, next)
		return err
	})
	if deniedAccount != 0 {
		_ = r.db.WithContext(ctx).Model(&model.AuthSession{}).Where("identity_account_id = ?", deniedAccount).Update("revoked_at", time.Now()).Error
	}
	if replaySID != "" {
		_ = r.Revoke(ctx, replaySID)
	}
	return out, err
}
