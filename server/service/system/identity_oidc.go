package system

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/url"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	result "github.com/flipped-aurora/gin-vue-admin/server/model/system/response"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type identityProviderState struct {
	sync.Mutex
	provider *oidc.Provider
}
type providerTokens struct {
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
}

func (r *identityRuntime) oidcProvider(ctx context.Context) (*oidc.Provider, error) {
	r.providerState.Lock()
	defer r.providerState.Unlock()
	if r.providerState.provider != nil {
		return r.providerState.provider, nil
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, r.http), r.cfg.Issuer)
	if err != nil {
		return nil, ErrIdentityUnavailable
	}
	r.providerState.provider = provider
	return provider, nil
}
func (r *identityRuntime) oauthConfig(provider *oidc.Provider) oauth2.Config {
	return oauth2.Config{ClientID: r.cfg.ClientID, ClientSecret: r.cfg.ClientSecret, RedirectURL: r.cfg.RedirectURL, Endpoint: provider.Endpoint(), Scopes: []string{oidc.ScopeOpenID, "profile", "email"}}
}

func (r *identityRuntime) BeginLogin(ctx context.Context, reauthenticate bool) (location, state, browser string, err error) {
	provider, err := r.oidcProvider(ctx)
	if err != nil {
		return "", "", "", err
	}
	state, browser = secret(), secret()
	nonce, verifier := secret(), oauth2.GenerateVerifier()
	transaction := model.OIDCLoginTransaction{StateHash: digest(state), BrowserHash: digest(browser), Nonce: nonce, Verifier: verifier, ExpiresAt: time.Now().Add(5 * time.Minute)}
	if err = r.db.WithContext(ctx).Create(&transaction).Error; err != nil {
		return "", "", "", err
	}
	cfg := r.oauthConfig(provider)
	options := []oauth2.AuthCodeOption{oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)}
	if reauthenticate {
		options = append(options, oauth2.SetAuthURLParam("prompt", "login"))
	}
	if acr := r.cfg.ConsoleMFAACR; acr != "" {
		claims, err := json.Marshal(map[string]any{"id_token": map[string]any{"acr": map[string]any{"essential": true, "values": []string{acr}}}})
		if err != nil {
			return "", "", "", ErrIdentityUnavailable
		}
		options = append(options, oauth2.SetAuthURLParam("claims", string(claims)))
	}
	return cfg.AuthCodeURL(state, options...), state, browser, nil
}

func (r *identityRuntime) CompleteLogin(ctx context.Context, state, browser, code string) (result.IdentityLogin, error) {
	if state == "" || browser == "" || code == "" || len(state) > 256 || len(browser) > 256 || len(code) > 4096 {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	var transaction model.OIDCLoginTransaction
	if err := r.db.WithContext(ctx).First(&transaction, "state_hash = ?", digest(state)).Error; err != nil {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	if !time.Now().Before(transaction.ExpiresAt) || subtle.ConstantTimeCompare([]byte(transaction.BrowserHash), []byte(digest(browser))) != 1 {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	removed := r.db.WithContext(ctx).Where("state_hash = ? AND browser_hash = ?", transaction.StateHash, transaction.BrowserHash).Delete(&model.OIDCLoginTransaction{})
	if removed.Error != nil {
		return result.IdentityLogin{}, removed.Error
	}
	if removed.RowsAffected != 1 {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	provider, err := r.oidcProvider(ctx)
	if err != nil {
		return result.IdentityLogin{}, err
	}
	cfg := r.oauthConfig(provider)
	token, err := cfg.Exchange(oidc.ClientContext(ctx, r.http), code, oauth2.VerifierOption(transaction.Verifier))
	if err != nil {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	rawID, _ := token.Extra("id_token").(string)
	idToken, err := provider.Verifier(&oidc.Config{ClientID: r.cfg.ClientID}).Verify(oidc.ClientContext(ctx, r.http), rawID)
	if err != nil || idToken.Subject == "" || len(idToken.Subject) > 191 || subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(transaction.Nonce)) != 1 || token.RefreshToken == "" {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	var payload struct {
		SID string `json:"sid"`
		AZP string `json:"azp"`
		ACR string `json:"acr"`
	}
	if idToken.Claims(&payload) != nil || payload.AZP != "" && payload.AZP != r.cfg.ClientID || len(idToken.Audience) > 1 && payload.AZP == "" {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	if r.cfg.ConsoleMFAACR != "" && payload.ACR != r.cfg.ConsoleMFAACR {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	if r.cfg.RequireCompanyAdmission {
		var account model.IdentityAccount
		if err = r.db.WithContext(ctx).First(&account, "issuer = ? AND subject = ? AND admin_user_id > 0", r.cfg.Issuer, idToken.Subject).Error; err != nil {
			return result.IdentityLogin{}, ErrIdentityDenied
		}
		if err = r.checkConsoleAdmission(ctx, account.ID); err != nil {
			return result.IdentityLogin{}, err
		}
	}
	remote, remoteErr := r.directory.User(ctx, idToken.Subject)
	if err = remoteErr; err != nil {
		return result.IdentityLogin{}, err
	}
	account, err := r.ensureAdminAccount(ctx, remote)
	if err != nil {
		return result.IdentityLogin{}, err
	}

	if err = r.syncIdentityProfile(ctx, account, remote); err != nil {
		return result.IdentityLogin{}, err
	}
	var user model.SysUser
	if err = r.db.WithContext(ctx).Preload("Authorities").Preload("Authority").First(&user, account.AdminUserID).Error; err != nil || user.Enable != 1 {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	if len(user.Authorities) == 0 {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	MenuServiceApp.UserAuthorityDefaultRouterWithDB(r.db, &user)
	encrypted, err := r.seal(providerTokens{RefreshToken: token.RefreshToken, IDToken: rawID})
	if err != nil {
		return result.IdentityLogin{}, err
	}
	session := model.AuthSession{IdentityAccountID: account.ID, Kind: identityAdmin, UserID: user.ID, AuthorityID: user.AuthorityId, ProviderSID: payload.SID, ProviderTokens: encrypted, AuthenticationACR: payload.ACR}
	// Fail before creating a session when the default role was removed.
	if _, err = r.localUser(ctx, session); err != nil {
		return result.IdentityLogin{}, ErrIdentityDenied
	}
	return r.newSession(ctx, session, user)
}

func (r *identityRuntime) refreshProvider(ctx context.Context, session *model.AuthSession) error {
	var stored providerTokens
	if err := r.unseal(session.ProviderTokens, &stored); err != nil {
		return ErrIdentityDenied
	}
	provider, err := r.oidcProvider(ctx)
	if err != nil {
		return err
	}
	cfg := r.oauthConfig(provider)
	token, err := cfg.TokenSource(oidc.ClientContext(ctx, r.http), &oauth2.Token{RefreshToken: stored.RefreshToken, Expiry: time.Now().Add(-time.Hour)}).Token()
	if err != nil {
		var failure *oauth2.RetrieveError
		if errors.As(err, &failure) && (failure.ErrorCode == "invalid_grant" || failure.ErrorCode == "invalid_token") {
			return ErrIdentityDenied
		}
		return ErrIdentityUnavailable
	}
	if token.RefreshToken != "" {
		stored.RefreshToken = token.RefreshToken
	}
	if rawID, ok := token.Extra("id_token").(string); ok && rawID != "" {
		verified, err := provider.Verifier(&oidc.Config{ClientID: r.cfg.ClientID}).Verify(oidc.ClientContext(ctx, r.http), rawID)
		if err != nil {
			return ErrIdentityDenied
		}
		var account model.IdentityAccount
		if err = r.db.WithContext(ctx).First(&account, session.IdentityAccountID).Error; err != nil || verified.Subject != account.Subject {
			return ErrIdentityDenied
		}
		stored.IDToken = rawID
	}
	encrypted, err := r.seal(stored)
	if err != nil {
		return err
	}
	session.ProviderTokens = encrypted
	return r.db.WithContext(ctx).Model(session).Update("provider_tokens", encrypted).Error
}

func (r *identityRuntime) Logout(ctx context.Context, sid string, global bool) (string, error) {
	var session model.AuthSession
	if err := r.db.WithContext(ctx).First(&session, "id = ?", sid).Error; err != nil {
		return "", err
	}
	if err := r.Revoke(ctx, sid); err != nil {
		return "", err
	}
	if session.Kind != identityAdmin || !global {
		return "", nil
	}
	var stored providerTokens
	if r.unseal(session.ProviderTokens, &stored) != nil {
		return "", ErrIdentityDenied
	}
	return r.browserLogoutURL(ctx, stored.IDToken)
}

// SwitchAccountURL leaves the logout decision to the identity provider's browser confirmation.
func (r *identityRuntime) SwitchAccountURL(ctx context.Context) (string, error) {
	return r.browserLogoutURL(ctx, "")
}

func (r *identityRuntime) browserLogoutURL(ctx context.Context, idToken string) (string, error) {
	provider, err := r.oidcProvider(ctx)
	if err != nil {
		return "", err
	}
	var metadata struct {
		EndSessionEndpoint string `json:"end_session_endpoint"`
	}
	if provider.Claims(&metadata) != nil || metadata.EndSessionEndpoint == "" {
		return "", ErrIdentityUnavailable
	}
	endpoint, err := url.Parse(metadata.EndSessionEndpoint)
	if err != nil || endpoint.Host == "" || endpoint.User != nil || endpoint.Fragment != "" ||
		!(endpoint.Scheme == "https" || endpoint.Scheme == "http" && r.cfg.AllowsHTTPHost(endpoint.Hostname())) {
		return "", ErrIdentityUnavailable
	}
	q := endpoint.Query()
	q.Del("id_token_hint")
	if idToken != "" {
		q.Set("id_token_hint", idToken)
	}
	q.Set("client_id", r.cfg.ClientID)
	q.Set("post_logout_redirect_uri", r.cfg.LogoutRedirectURL)
	endpoint.RawQuery = q.Encode()
	return endpoint.String(), nil
}

func (r *identityRuntime) BackchannelLogout(ctx context.Context, raw string) error {
	if raw == "" || len(raw) > 16384 {
		return ErrIdentityDenied
	}
	provider, err := r.oidcProvider(ctx)
	if err != nil {
		return err
	}
	token, err := provider.Verifier(&oidc.Config{ClientID: r.cfg.ClientID, SkipExpiryCheck: true}).Verify(oidc.ClientContext(ctx, r.http), raw)
	if err != nil {
		return ErrIdentityDenied
	}
	var claims struct {
		JTI       string         `json:"jti"`
		SID       string         `json:"sid"`
		Nonce     *string        `json:"nonce"`
		IssuedAt  int64          `json:"iat"`
		ExpiresAt *int64         `json:"exp"`
		Events    map[string]any `json:"events"`
	}
	if token.Claims(&claims) != nil || claims.JTI == "" || claims.Nonce != nil || claims.IssuedAt == 0 || time.Since(time.Unix(claims.IssuedAt, 0)) > 5*time.Minute || time.Unix(claims.IssuedAt, 0).After(time.Now().Add(30*time.Second)) || claims.SID == "" && token.Subject == "" {
		return ErrIdentityDenied
	}
	event, ok := claims.Events["http://schemas.openid.net/event/backchannel-logout"]
	if !ok {
		return ErrIdentityDenied
	}
	if _, ok = event.(map[string]any); !ok {
		return ErrIdentityDenied
	}
	if claims.ExpiresAt != nil && time.Now().Unix() >= *claims.ExpiresAt {
		return ErrIdentityDenied
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		receipt := model.OIDCLogoutEvent{Digest: digest(r.cfg.Issuer + "\x00" + claims.JTI), ExpiresAt: time.Now().Add(10 * time.Minute)}
		created := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&receipt)
		if created.Error != nil {
			return created.Error
		}
		if created.RowsAffected == 0 {
			return nil
		}
		accounts := tx.Model(&model.IdentityAccount{}).Select("id").Where("issuer = ?", r.cfg.Issuer)
		if token.Subject != "" {
			accounts = accounts.Where("subject = ?", token.Subject)
		}
		sessions := tx.Model(&model.AuthSession{}).Where("kind = ? AND identity_account_id IN (?)", identityAdmin, accounts)
		if claims.SID != "" {
			sessions = sessions.Where("provider_sid = ?", claims.SID)
		}
		return sessions.Update("revoked_at", time.Now()).Error
	})
}

// Cleanup retains used grants until their session expires, preserving replay detection.
func (r *identityRuntime) Cleanup(ctx context.Context) error {
	for _, table := range []any{&model.IdentityRateBucket{}, &model.OIDCLoginTransaction{}, &model.OIDCLogoutEvent{}, &model.AuthRefreshGrant{}, &model.AuthSession{}} {
		if err := r.db.WithContext(ctx).Where("expires_at < ?", time.Now().Add(-24*time.Hour)).Delete(table).Error; err != nil {
			return err
		}
	}
	return nil
}
