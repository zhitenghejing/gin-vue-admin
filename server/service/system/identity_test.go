package system

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	gormadapter "github.com/casbin/gorm-adapter/v3"
	"github.com/flipped-aurora/gin-vue-admin/server/config"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	result "github.com/flipped-aurora/gin-vue-admin/server/model/system/response"
	"github.com/glebarez/sqlite"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type identityTestDirectory struct {
	users       map[string]directoryUser
	ended       []string
	unavailable bool
}

func (d *identityTestDirectory) User(_ context.Context, id string) (directoryUser, error) {
	if d.unavailable {
		return directoryUser{}, ErrIdentityUnavailable
	}
	u, ok := d.users[id]
	if !ok || !u.Enabled {
		return u, ErrIdentityDenied
	}
	return u, nil
}
func (d *identityTestDirectory) Create(_ context.Context, u directoryUser) (directoryUser, error) {
	u.ID = uuid.NewString()
	u.Credentials = nil
	d.users[u.ID] = u
	return u, nil
}
func (d *identityTestDirectory) Update(_ context.Context, u directoryUser) error {
	d.users[u.ID] = u
	return nil
}
func (d *identityTestDirectory) EndSessions(_ context.Context, id string) error {
	d.ended = append(d.ended, id)
	return nil
}

func newIdentityTestRuntime(t *testing.T) (*identityRuntime, *identityTestDirectory) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&model.IdentityAccount{}, &model.ConsoleAdmission{}, &model.AuthSession{}, &model.AuthRefreshGrant{}, &model.OIDCLoginTransaction{}, &model.OIDCLogoutEvent{}, &model.IdentityRateBucket{}, &model.SysUser{}, &model.SysAuthority{}))
	directory := &identityTestDirectory{users: map[string]directoryUser{}}
	r := &identityRuntime{db: db, cfg: config.Identity{Enabled: true, Issuer: "https://id.example/realms/test", ClientID: "admin", ClientSecret: "client-secret", ServiceClientID: "directory", ServiceClientSecret: "directory-secret", RedirectURL: "https://app.example/api/admin/auth/callback", FrontendURL: "https://app.example/#/auth/callback", LogoutRedirectURL: "https://app.example/#/login", EncryptionKey: base64.StdEncoding.EncodeToString(make([]byte, 32))}, jwt: config.JWT{Issuer: "platform", SigningKey: strings.Repeat("b", 32)}, directory: directory, http: &http.Client{Timeout: time.Second}, providerState: &identityProviderState{}}
	r.refreshSessionProvider = func(context.Context, *model.AuthSession) error { return nil }
	return r, directory
}

func testAdminLogin(t *testing.T, r *identityRuntime, d *identityTestDirectory, subject string) (result.IdentityLogin, error) {
	t.Helper()
	ctx := context.Background()
	d.users[subject] = directoryUser{ID: subject, Enabled: true}
	role := model.SysAuthority{AuthorityId: 17, AuthorityName: "viewer", DefaultRouter: "dashboard"}
	r.db.FirstOrCreate(&role, "authority_id = ?", 17)
	user := model.SysUser{Username: subject, UUID: uuid.New(), Enable: 1, AuthorityId: 17, Authorities: []model.SysAuthority{role}}
	if err := r.db.Create(&user).Error; err != nil {
		return result.IdentityLogin{}, err
	}
	if err := r.BindAdmin(ctx, user.ID, subject); err != nil {
		return result.IdentityLogin{}, err
	}
	var account model.IdentityAccount
	if err := r.db.Where("subject = ?", subject).First(&account).Error; err != nil {
		return result.IdentityLogin{}, err
	}
	return r.newSession(ctx, model.AuthSession{IdentityAccountID: account.ID, Kind: identityAdmin, UserID: user.ID, AuthorityID: 17}, user)
}

func TestIdentityAdminSessionIsolation(t *testing.T) {
	r, d := newIdentityTestRuntime(t)
	ctx := context.Background()
	login, err := testAdminLogin(t, r, d, "admin-one")
	require.NoError(t, err)
	_, _, err = r.Validate(ctx, login.Token, "app")
	require.ErrorIs(t, err, ErrIdentityDenied)
	claims, user, err := r.Validate(ctx, login.Token, "admin")
	require.NoError(t, err)
	require.Equal(t, "admin", claims.PrincipalType)
	require.IsType(t, model.SysUser{}, user)
	replica := *r
	require.NoError(t, replica.Revoke(ctx, claims.SessionID))
	_, _, err = r.Validate(ctx, login.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
}

func TestCompanyConsoleAdmissionAndMFA(t *testing.T) {
	r, d := newIdentityTestRuntime(t)
	ctx := context.Background()
	login, err := testAdminLogin(t, r, d, "employee")
	require.NoError(t, err)
	user := login.User.(model.SysUser)
	r.cfg.RequireCompanyAdmission = true
	r.cfg.ConsoleMFAACR = "company-mfa"
	_, _, err = r.Validate(ctx, login.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)

	require.NoError(t, r.SetCompanyConsoleAdmission(ctx, user.ID, true))
	_, _, err = r.Validate(ctx, login.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied, "a pre-MFA session must not acquire the new capability")
	var account model.IdentityAccount
	require.NoError(t, r.db.First(&account, "admin_user_id = ?", user.ID).Error)
	mfa, err := r.newSession(ctx, model.AuthSession{IdentityAccountID: account.ID, Kind: identityAdmin, UserID: user.ID, AuthorityID: user.AuthorityId, AuthenticationACR: r.cfg.ConsoleMFAACR}, user)
	require.NoError(t, err)
	_, _, err = r.Validate(ctx, mfa.Token, "admin")
	require.NoError(t, err)
	require.NoError(t, r.SetCompanyConsoleAdmission(ctx, user.ID, false))
	_, _, err = r.Validate(ctx, mfa.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
	require.True(t, d.users["employee"].Enabled)
	require.Empty(t, d.ended)
}

func TestCreateManagedAdminWithConsoleAdmission(t *testing.T) {
	r, directory := newIdentityTestRuntime(t)
	r.cfg.RequireCompanyAdmission = true
	ctx := context.Background()
	user := model.SysUser{Username: " Alice ", Password: "temporary-password", NickName: "运维小组", AuthorityId: 17, Enable: 1}
	options := ManagedAdminOptions{FirstName: "丽", LastName: "李", ConsoleAdmission: true}

	created, err := r.CreateManagedAdmin(ctx, user, options)
	require.NoError(t, err)
	require.Equal(t, "alice", created.Username)
	account, err := r.managedAdminAccount(r.db, created.ID)
	require.NoError(t, err)
	require.NoError(t, r.checkConsoleAdmission(ctx, account.ID))
	remote := directory.users[account.Subject]
	require.Equal(t, "丽", remote.FirstName)
	require.Equal(t, "李", remote.LastName)

	require.NoError(t, r.syncIdentityProfile(ctx, account, remote))
	require.NoError(t, r.db.First(&created, created.ID).Error)
	require.Equal(t, "运维小组", created.NickName)
	created.NickName = "平台运维"
	require.NoError(t, r.UpdateManagedAdmin(ctx, 0, created))
	require.Equal(t, "丽", directory.users[account.Subject].FirstName)

	require.NoError(t, r.SetCompanyConsoleAdmission(ctx, created.ID, false))
	require.ErrorIs(t, r.checkConsoleAdmission(ctx, account.ID), ErrIdentityDenied)
	require.True(t, directory.users[account.Subject].Enabled)
}

func TestCreateManagedAdminRejectsLegacyUsernameConflict(t *testing.T) {
	r, directory := newIdentityTestRuntime(t)
	require.NoError(t, r.db.Create(&model.SysUser{Username: "\tÄnne ", Enable: 1}).Error)
	user := model.SysUser{Username: "änne", Password: "temporary-password", NickName: "新版用户", AuthorityId: 17, Enable: 1}
	_, err := r.CreateManagedAdmin(context.Background(), user, ManagedAdminOptions{})
	require.ErrorIs(t, err, ErrIdentityUsernameTaken)
	require.Empty(t, directory.users)
}

func TestCreateManagedAdminRollsBackWhenAdmissionCannotBeSaved(t *testing.T) {
	r, directory := newIdentityTestRuntime(t)
	r.cfg.RequireCompanyAdmission = true
	require.NoError(t, r.db.Migrator().DropTable(&model.ConsoleAdmission{}))
	user := model.SysUser{Username: "rollback", Password: "temporary-password", NickName: "运维人员", AuthorityId: 17, Enable: 1}
	_, err := r.CreateManagedAdmin(context.Background(), user, ManagedAdminOptions{ConsoleAdmission: true})
	require.Error(t, err)
	var count int64
	require.NoError(t, r.db.Model(&model.SysUser{}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, r.db.Model(&model.IdentityAccount{}).Count(&count).Error)
	require.Zero(t, count)
	require.Len(t, directory.users, 1)
	for _, remote := range directory.users {
		require.False(t, remote.Enabled)
	}
}

func TestIdentityRefreshRotationReplayAndAbsoluteLifetime(t *testing.T) {
	r, d := newIdentityTestRuntime(t)
	ctx := context.Background()
	login, err := testAdminLogin(t, r, d, "refresh-user")
	require.NoError(t, err)
	// Refresh credentials cannot cross identity types.
	_, err = r.Refresh(ctx, login.RefreshToken, "app")
	require.ErrorIs(t, err, ErrIdentityDenied)
	next, err := r.Refresh(ctx, login.RefreshToken, "admin")
	require.NoError(t, err)
	require.NotEqual(t, login.RefreshToken, next.RefreshToken)
	_, err = r.Refresh(ctx, login.RefreshToken, "admin")
	require.ErrorIs(t, err, ErrIdentityRefreshBusy)
	old := time.Now().Add(-10 * time.Second)
	require.NoError(t, r.db.Model(&model.AuthRefreshGrant{}).Where("digest = ?", digest(login.RefreshToken)).Update("used_at", old).Error)
	_, err = r.Refresh(ctx, login.RefreshToken, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
	_, _, err = r.Validate(ctx, next.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
	login, err = testAdminLogin(t, r, d, "expiry-user")
	require.NoError(t, err)
	require.NoError(t, r.db.Model(&model.AuthSession{}).Where("id = (SELECT session_id FROM auth_refresh_grants WHERE digest = ?)", digest(login.RefreshToken)).Update("expires_at", time.Now().Add(-time.Second)).Error)
	_, err = r.Refresh(ctx, login.RefreshToken, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
}

func TestIdentityDisableAndProviderFailure(t *testing.T) {
	r, d := newIdentityTestRuntime(t)
	ctx := context.Background()
	one, err := testAdminLogin(t, r, d, "disable-user")
	require.NoError(t, err)
	require.NoError(t, r.db.Model(&model.AuthSession{}).Where("kind = ?", "admin").Update("identity_checked_at", time.Now().Add(-2*time.Minute)).Error)
	d.unavailable = true
	_, _, err = r.Validate(ctx, one.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityUnavailable)
	d.unavailable = false
	user := d.users["disable-user"]
	user.Enabled = false
	d.users["disable-user"] = user
	_, _, err = r.Validate(ctx, one.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
	var active int64
	require.NoError(t, r.db.Model(&model.AuthSession{}).Where("revoked_at IS NULL").Count(&active).Error)
	require.Zero(t, active)
}

func TestIdentityBindingCannotReassignOrGrantByName(t *testing.T) {
	r, d := newIdentityTestRuntime(t)
	ctx := context.Background()
	user1 := model.SysUser{Username: "same-name", Enable: 1}
	user2 := model.SysUser{Username: "second", Enable: 1}
	require.NoError(t, r.db.Create(&user1).Error)
	require.NoError(t, r.db.Create(&user2).Error)
	d.users["subject-one"] = directoryUser{ID: "subject-one", Username: "same-name", Enabled: true}
	d.users["subject-two"] = directoryUser{ID: "subject-two", Enabled: true}
	require.NoError(t, r.BindAdmin(ctx, user1.ID, "subject-one"))
	require.NoError(t, r.BindAdmin(ctx, user1.ID, "subject-one"))
	require.Error(t, r.BindAdmin(ctx, user2.ID, "subject-one"))
	require.Error(t, r.BindAdmin(ctx, user1.ID, "subject-two"))
	var account model.IdentityAccount
	require.NoError(t, r.db.Where("subject = ?", "subject-one").First(&account).Error)
	require.Equal(t, user1.ID, account.AdminUserID)
}

func TestIdentityEncryptionBindsIssuer(t *testing.T) {
	r, _ := newIdentityTestRuntime(t)
	encrypted, err := r.seal(providerTokens{RefreshToken: "sensitive"})
	require.NoError(t, err)
	require.NotContains(t, encrypted, "sensitive")
	var tokens providerTokens
	require.NoError(t, r.unseal(encrypted, &tokens))
	require.Equal(t, "sensitive", tokens.RefreshToken)
	other := *r
	other.cfg.Issuer = "https://other.example/realms/test"
	require.Error(t, other.unseal(encrypted, &tokens))
	require.Error(t, r.unseal("bad", &tokens))
}

func TestIdentityRejectsForgedTokenClaims(t *testing.T) {
	r, d := newIdentityTestRuntime(t)
	ctx := context.Background()
	login, err := testAdminLogin(t, r, d, "forged")
	require.NoError(t, err)
	token, _, err := new(jwt.Parser).ParseUnverified(login.Token, jwt.MapClaims{})
	require.NoError(t, err)
	claims := token.Claims.(jwt.MapClaims)
	for name, value := range map[string]any{"aud": "platform-app", "principal_type": "app", "token_use": "refresh", "iss": "attacker", "sub": "99999"} {
		saved := claims[name]
		claims[name] = value
		forged, e := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(r.jwt.SigningKey))
		require.NoError(t, e)
		_, _, e = r.Validate(ctx, forged, "admin")
		require.ErrorIs(t, e, ErrIdentityDenied)
		claims[name] = saved
	}
	wrongAlgorithm, err := jwt.NewWithClaims(jwt.SigningMethodHS384, claims).SignedString([]byte(r.jwt.SigningKey))
	require.NoError(t, err)
	_, _, err = r.Validate(ctx, wrongAlgorithm, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
}

func TestIdentitySwitchAccountUsesRegisteredLogoutWithoutTokenHint(t *testing.T) {
	r, _ := newIdentityTestRuntime(t)
	var issuer string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer": issuer, "authorization_endpoint": issuer + "/auth", "token_endpoint": issuer + "/token",
			"jwks_uri": issuer + "/certs", "end_session_endpoint": issuer + "/logout?id_token_hint=discard",
		})
	}))
	t.Cleanup(server.Close)
	issuer = server.URL + "/realms/test"
	r.cfg.Issuer = issuer
	r.cfg.LogoutRedirectURL = "https://company.example/"
	r.http = server.Client()
	target, err := r.SwitchAccountURL(context.Background())
	require.NoError(t, err)
	endpoint, err := url.Parse(target)
	require.NoError(t, err)
	require.Equal(t, "/realms/test/logout", endpoint.Path)
	require.Equal(t, r.cfg.ClientID, endpoint.Query().Get("client_id"))
	require.Equal(t, r.cfg.LogoutRedirectURL, endpoint.Query().Get("post_logout_redirect_uri"))
	require.False(t, endpoint.Query().Has("id_token_hint"))
}

func TestIdentityOIDCAndSignedLogout(t *testing.T) {
	r, d := newIdentityTestRuntime(t)
	ctx := context.Background()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	var issuer, nonce, challenge string
	subject := "admin-subject"
	exchanges := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/realms/test/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/auth", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/certs", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/realms/test/certs", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "use": "sig", "alg": "RS256", "kid": "test-key", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
	})
	mux.HandleFunc("/realms/test/token", func(w http.ResponseWriter, req *http.Request) {
		_ = req.ParseForm()
		exchanges++
		require.Equal(t, "valid-code", req.Form.Get("code"))
		require.NotEmpty(t, req.Form.Get("code_verifier"))
		require.Equal(t, challenge, pkceChallenge(req.Form.Get("code_verifier")))
		claims := jwt.MapClaims{"iss": issuer, "sub": subject, "aud": "admin", "exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(), "nonce": nonce, "sid": "kc-session"}
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["kid"] = "test-key"
		signed, e := token.SignedString(key)
		require.NoError(t, e)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access", "token_type": "Bearer", "expires_in": 60, "refresh_token": "provider-refresh", "id_token": signed})
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	issuer = server.URL + "/realms/test"
	r.cfg.Issuer = issuer
	r.http = server.Client()
	d.users["admin-subject"] = directoryUser{ID: "admin-subject", Enabled: true}
	role := model.SysAuthority{AuthorityId: 17, AuthorityName: "viewer", DefaultRouter: "dashboard"}
	require.NoError(t, r.db.Create(&role).Error)
	user := model.SysUser{Username: "admin", UUID: uuid.New(), Enable: 1, AuthorityId: 17, Authority: role, Authorities: []model.SysAuthority{role}}
	require.NoError(t, r.db.Create(&user).Error)
	require.NoError(t, r.BindAdmin(ctx, user.ID, "admin-subject"))
	target, state, browser, err := r.BeginLogin(ctx, false)
	require.NoError(t, err)
	u, err := url.Parse(target)
	require.NoError(t, err)
	require.Empty(t, u.Query().Get("prompt"))
	nonce = u.Query().Get("nonce")
	challenge = u.Query().Get("code_challenge")
	require.Equal(t, state, u.Query().Get("state"))
	_, err = r.CompleteLogin(ctx, state, "wrong-browser", "valid-code")
	require.ErrorIs(t, err, ErrIdentityDenied)
	require.Zero(t, exchanges)
	login, err := r.CompleteLogin(ctx, state, browser, "valid-code")
	require.NoError(t, err)
	require.Equal(t, 1, exchanges)
	_, err = r.CompleteLogin(ctx, state, browser, "valid-code")
	require.ErrorIs(t, err, ErrIdentityDenied)
	claims, _, err := r.Validate(ctx, login.Token, "admin")
	require.NoError(t, err)
	_, _, err = r.Validate(ctx, login.Token, "app")
	require.ErrorIs(t, err, ErrIdentityDenied)
	logout := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": issuer, "aud": "admin", "sub": "admin-subject", "sid": "kc-session", "iat": time.Now().Unix(), "jti": "logout-1", "events": map[string]any{"http://schemas.openid.net/event/backchannel-logout": map[string]any{}}})
	logout.Header["kid"] = "test-key"
	signed, err := logout.SignedString(key)
	require.NoError(t, err)
	require.NoError(t, r.BackchannelLogout(ctx, signed))
	require.NoError(t, r.BackchannelLogout(ctx, signed))
	_, _, err = r.Validate(ctx, login.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
	var session model.AuthSession
	require.NoError(t, r.db.First(&session, "id = ?", claims.SessionID).Error)
	require.NotNil(t, session.RevokedAt)
	// A verified identity that exists only in Keycloak is provisioned on its first callback.
	r.cfg.AutoProvision = true
	r.cfg.DefaultAuthorityID = 999001
	require.NoError(t, r.db.AutoMigrate(&model.SysBaseMenu{}, &gormadapter.CasbinRule{}))
	require.NoError(t, r.InitLoginRole(ctx))
	subject = "first-login-subject"
	d.users[subject] = directoryUser{ID: subject, Username: "kc-first-login", Enabled: true}
	target, state, browser, err = r.BeginLogin(ctx, true)
	require.NoError(t, err)
	u, err = url.Parse(target)
	require.NoError(t, err)
	require.Equal(t, "login", u.Query().Get("prompt"))
	nonce = u.Query().Get("nonce")
	challenge = u.Query().Get("code_challenge")
	firstLogin, err := r.CompleteLogin(ctx, state, browser, "valid-code")
	require.NoError(t, err)
	require.Equal(t, uint(999001), firstLogin.User.(model.SysUser).AuthorityId)
	_, _, err = r.Validate(ctx, firstLogin.Token, "admin")
	require.NoError(t, err)

	// An ordinary signed ID token is not a logout message.
	invalid := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": issuer, "aud": "admin", "sub": "admin-subject", "iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(), "jti": "not-logout"})
	invalid.Header["kid"] = "test-key"
	raw, err := invalid.SignedString(key)
	require.NoError(t, err)
	require.ErrorIs(t, r.BackchannelLogout(ctx, raw), ErrIdentityDenied)
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func TestIdentityRefreshDisablePersistsRevocation(t *testing.T) {
	r, d := newIdentityTestRuntime(t)
	ctx := context.Background()
	login, err := testAdminLogin(t, r, d, "refresh-disabled")
	require.NoError(t, err)
	remote := d.users["refresh-disabled"]
	remote.Enabled = false
	d.users["refresh-disabled"] = remote
	_, err = r.Refresh(ctx, login.RefreshToken, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
	var active int64
	require.NoError(t, r.db.Model(&model.AuthSession{}).Where("revoked_at IS NULL").Count(&active).Error)
	require.Zero(t, active)
}

func TestIdentityManagedLifecyclePreservesBusinessIdentity(t *testing.T) {
	r, d := newIdentityTestRuntime(t)
	ctx := context.Background()
	login, err := testAdminLogin(t, r, d, "lifecycle")
	require.NoError(t, err)
	user := login.User.(model.SysUser)
	user.NickName = "Managed Name"
	user.Email = "managed@example.invalid"
	user.Enable = 2
	require.NoError(t, r.UpdateManagedAdmin(ctx, 1, user))
	require.False(t, d.users["lifecycle"].Enabled)
	require.Contains(t, d.ended, "lifecycle")
	_, _, err = r.Validate(ctx, login.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
	user.Enable = 1
	require.NoError(t, r.UpdateManagedAdmin(ctx, 1, user))
	require.True(t, d.users["lifecycle"].Enabled)
	// Old sessions remain revoked after re-enabling the account.
	_, _, err = r.Validate(ctx, login.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
	require.NoError(t, r.DeleteManagedAdmin(ctx, 1, user.ID))
	require.True(t, d.users["lifecycle"].Enabled)
	var archived model.SysUser
	require.NoError(t, r.db.Unscoped().First(&archived, user.ID).Error)
	require.True(t, archived.DeletedAt.Valid)
	var account model.IdentityAccount
	require.NoError(t, r.db.Where("subject = ?", "lifecycle").First(&account).Error)
	require.Zero(t, account.AdminUserID)
	require.Nil(t, account.AdminBindingKey)
	require.True(t, account.AdminDetached)
	r.cfg.AutoProvision = true
	_, err = r.ensureAdminAccount(ctx, d.users["lifecycle"])
	require.ErrorIs(t, err, ErrIdentityDenied)
}

func TestManagedDisableRemainsClosedWhenKeycloakIsUnavailable(t *testing.T) {
	r, d := newIdentityTestRuntime(t)
	ctx := context.Background()
	login, err := testAdminLogin(t, r, d, "disable-unavailable")
	require.NoError(t, err)
	user := login.User.(model.SysUser)
	user.Enable = 2
	d.unavailable = true
	require.ErrorIs(t, r.UpdateManagedAdmin(ctx, 1, user), ErrManagedAdminDisablePending)
	require.True(t, d.users[user.Username].Enabled)
	_, _, err = r.Validate(ctx, login.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)

	// A provider response from before the disable cannot reopen the local account.
	require.NoError(t, r.syncIdentityProfile(ctx, model.IdentityAccount{AdminUserID: user.ID}, d.users[user.Username]))
	var current model.SysUser
	require.NoError(t, r.db.First(&current, user.ID).Error)
	require.Equal(t, 2, current.Enable)

	// Local removal does not require the shared provider to be reachable.
	require.NoError(t, r.DeleteManagedAdmin(ctx, 1, user.ID))
	require.True(t, d.users[user.Username].Enabled)
	require.ErrorIs(t, r.db.First(&model.SysUser{}, user.ID).Error, gorm.ErrRecordNotFound)
}

func TestIdentityIssuerHostnameMigration(t *testing.T) {
	r, d := newIdentityTestRuntime(t)
	ctx := context.Background()
	login, err := testAdminLogin(t, r, d, "migrate-issuer")
	require.NoError(t, err)
	oldIssuer := r.cfg.Issuer
	r.cfg.Issuer = "https://new-id.example/keycloak/realms/test"
	require.NoError(t, r.RebindIssuer(ctx, oldIssuer))
	var account model.IdentityAccount
	require.NoError(t, r.db.Where("subject = ?", "migrate-issuer").First(&account).Error)
	require.Equal(t, r.cfg.Issuer, account.Issuer)
	_, _, err = r.Validate(ctx, login.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
	require.ErrorIs(t, r.RebindIssuer(ctx, "https://old.example/realms/different"), ErrIdentityDenied)
}

func TestConsoleIdleDeadlineAndActivity(t *testing.T) {
	r, d := newIdentityTestRuntime(t)
	ctx := t.Context()
	login, err := testAdminLogin(t, r, d, "console-idle")
	require.NoError(t, err)
	require.NotEmpty(t, login.SessionID)
	require.InDelta(t, ConsoleIdleTimeout.Milliseconds(), login.IdleRemainingMS, 2000)
	require.InDelta(t, (8 * time.Hour).Milliseconds(), login.SessionRemainingMS, 2000)
	var session model.AuthSession
	read := func() time.Time {
		require.NoError(t, r.db.First(&session, "id = ?", login.SessionID).Error)
		return session.ExpiresAt
	}
	initial := read()
	require.Equal(t, 30*time.Minute, initial.Sub(session.CreatedAt))
	// Simulate polling near the deadline, including access token rotation.
	almost := time.Now().Add(90 * time.Second)
	require.NoError(t, r.db.Model(&session).Update("expires_at", almost).Error)
	next, err := r.Refresh(ctx, login.RefreshToken, "admin")
	require.NoError(t, err)
	require.True(t, almost.Equal(read()))
	require.LessOrEqual(t, next.ExpiresAt, almost.UnixMilli())
	_, _, err = r.Validate(ctx, next.Token, "admin")
	require.NoError(t, err)
	require.True(t, almost.Equal(read()))
	age := 12 * time.Second
	_, err = r.RefreshSession(ctx, next.RefreshToken, "admin", "other-tab", &age)
	require.ErrorIs(t, err, ErrIdentityRefreshBusy)
	_, err = r.RefreshSession(ctx, next.RefreshToken, "admin", "", &age)
	require.ErrorIs(t, err, ErrIdentityDenied)
	active, err := r.RefreshSession(ctx, next.RefreshToken, "admin", login.SessionID, &age)
	require.NoError(t, err)
	renewed := read()
	require.WithinDuration(t, time.Now().Add(ConsoleIdleTimeout-age), renewed, time.Second)
	var grant model.AuthRefreshGrant
	require.NoError(t, r.db.First(&grant, "digest = ?", digest(active.RefreshToken)).Error)
	require.True(t, renewed.Equal(grant.ExpiresAt))
	// A delayed report cannot shorten the deadline or push it beyond eight hours.
	stale := time.Minute
	require.Equal(t, renewed, consoleDeadline(session, time.Now(), &stale))
	session.CreatedAt = time.Now().Add(-8*time.Hour + time.Minute)
	require.Equal(t, session.CreatedAt.Add(8*time.Hour), consoleDeadline(session, time.Now(), &age))
	require.NoError(t, r.db.Model(&session).Update("expires_at", time.Now().Add(-time.Millisecond)).Error)
	_, err = r.RefreshSession(ctx, active.RefreshToken, "admin", login.SessionID, &age)
	require.ErrorIs(t, err, ErrIdentityDenied)
	_, _, err = r.Validate(ctx, active.Token, "admin")
	require.ErrorIs(t, err, ErrIdentityDenied)
}
