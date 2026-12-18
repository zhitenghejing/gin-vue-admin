package system

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
)

var ErrSiteClientPermission = errors.New("Keycloak 服务账号缺少 create-client 权限")
var ErrSiteClientConflict = errors.New("Keycloak 已存在同名客户端，但凭据不匹配")

// Site gateway credentials use the same issuer-bound encryption as OIDC
// secrets. A distinct envelope binds the ciphertext to one installation.
type gatewayEnvelope struct {
	Installation string
	Gateway      json.RawMessage
}

func (r *identityRuntime) SealSiteGateway(installation string, value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil || installation == "" {
		return "", ErrIdentityUnavailable
	}
	return r.seal(gatewayEnvelope{Installation: installation, Gateway: data})
}

func (r *identityRuntime) OpenSiteGateway(installation, encrypted string, dst any) error {
	var envelope gatewayEnvelope
	if err := r.unseal(encrypted, &envelope); err != nil || installation == "" || envelope.Installation != installation || json.Unmarshal(envelope.Gateway, dst) != nil {
		return ErrIdentityUnavailable
	}
	return nil
}

type siteClientSecret struct {
	ClientID string
	Value    string
}

func (r *identityRuntime) NewSiteClientSecret(clientID string) (string, error) {
	return r.seal(siteClientSecret{ClientID: clientID, Value: secret()})
}

func (r *identityRuntime) OpenSiteClientSecret(clientID, encrypted string) (string, error) {
	var credential siteClientSecret
	if err := r.unseal(encrypted, &credential); err != nil || credential.ClientID != clientID || len(credential.Value) != 43 {
		return "", ErrIdentityUnavailable
	}
	return credential.Value, nil
}

const NightingaleLoginTheme = "nightingale-ops"

type SiteClientOptions struct {
	// Persist a client-scoped registration token encrypted with the issuer key.
	RegistrationSaved func(string) error
	LoginTheme        string
	ACR               string
	BrowserFlow       string
	PasswordOnly      bool
}

func (r *identityRuntime) RegisterSiteClient(ctx context.Context, clientID, name string, redirects []string, encrypted string, options SiteClientOptions) error {
	credential, err := r.OpenSiteClientSecret(clientID, encrypted)
	if err != nil {
		return err
	}
	directory, ok := r.directory.(*keycloakDirectory)
	if !ok {
		return ErrIdentityUnavailable
	}
	if store := options.RegistrationSaved; store != nil {
		options.RegistrationSaved = func(token string) error {
			encrypted, err := r.seal(siteClientSecret{ClientID: "registration:" + clientID, Value: token})
			if err != nil {
				return err
			}
			return store(encrypted)
		}
	}
	return directory.registerSiteClient(ctx, clientID, name, redirects, credential, options)
}

func (d *keycloakDirectory) registerSiteClient(ctx context.Context, id, name string, redirects []string, credential string, options SiteClientOptions) error {
	access, err := d.token(ctx)
	if err != nil {
		return err
	}
	attributes := map[string]string{"pkce.code.challenge.method": "S256"}
	if options.LoginTheme != "" {
		attributes["login_theme"] = options.LoginTheme
	}
	if acr := options.ACR; acr != "" {
		level := 2
		if options.PasswordOnly {
			level = 1
			attributes["minimum.acr.value"] = acr
		}
		levels, _ := json.Marshal(map[string]int{acr: level})
		attributes["acr.loa.map"] = string(levels)
		attributes["default.acr.values"] = acr
	}
	definition := map[string]any{
		"clientId": id, "name": name, "secret": credential, "protocol": "openid-connect", "enabled": true,
		"publicClient": false, "standardFlowEnabled": true, "directAccessGrantsEnabled": false,
		"implicitFlowEnabled": false, "serviceAccountsEnabled": false, "fullScopeAllowed": false,
		"redirectUris": redirects, "attributes": attributes,
	}
	if browserFlow := options.BrowserFlow; browserFlow != "" {
		definition["authenticationFlowBindingOverrides"] = map[string]string{"browser": browserFlow}
	}
	body, err := json.Marshal(definition)
	if err != nil {
		return ErrIdentityUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.cfg.Issuer+"/clients-registrations/default", bytes.NewReader(body))
	if err != nil {
		return ErrIdentityUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		return ErrIdentityUnavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated:
		var client struct{ ClientID, Secret, RegistrationAccessToken string }
		if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&client) != nil || client.ClientID != id || client.Secret != credential {
			return ErrIdentityUnavailable
		}
		if client.RegistrationAccessToken != "" && options.RegistrationSaved != nil {
			return options.RegistrationSaved(client.RegistrationAccessToken)
		}
		return nil
	case http.StatusConflict:
		return d.verifySiteClient(ctx, id, credential)
	case http.StatusBadRequest:
		var problem struct {
			Code        string `json:"error"`
			Description string `json:"error_description"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&problem) == nil &&
			problem.Code == "invalid_client_metadata" && problem.Description == "Client Identifier in use" {
			return d.verifySiteClient(ctx, id, credential)
		}
		return ErrIdentityUnavailable
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrSiteClientPermission
	default:
		return ErrIdentityUnavailable
	}
}

// The saved secret distinguishes our previous registration from an unrelated client with the same ID.
func (d *keycloakDirectory) verifySiteClient(ctx context.Context, id, credential string) error {
	form := url.Values{"token": {"site-registration-retry"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.cfg.Issuer+"/protocol/openid-connect/token/introspect", strings.NewReader(form.Encode()))
	if err != nil {
		return ErrIdentityUnavailable
	}
	req.SetBasicAuth(id, credential)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := d.client.Do(req)
	if err != nil {
		return ErrIdentityUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrSiteClientConflict
	}
	var result struct{ Active *bool }
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil || result.Active == nil || *result.Active {
		return ErrIdentityUnavailable
	}
	return nil
}
