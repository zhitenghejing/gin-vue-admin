package system

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRemovalEmployeeRequiresExactBusinessOwner(t *testing.T) {
	id := uuid.NewString()
	deleted := 0
	r := customerKeycloakRuntime(t, func(w http.ResponseWriter, req *http.Request) {
		assert.Equal(t, customerDirectoryPath+"/employee-id", req.URL.Path)
		if req.Method == "DELETE" {
			deleted++
			w.WriteHeader(204)
			return
		}
		if deleted > 0 {
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"id": "employee-id", "attributes": map[string][]string{customerBusinessIDAttribute: {id}}})
	})
	require.NoError(t, ReserveCustomerEmployeeIdentity(r.db, r.cfg.Issuer, "employee-id"))
	run := func(business string) error {
		return r.RemoveCustomerEmployee(t.Context(), r.cfg.Issuer, "employee-id", business)
	}
	require.ErrorIs(t, run(uuid.NewString()), ErrCustomerIdentityConflict)
	require.Zero(t, deleted)
	require.NoError(t, run(id))
	require.NoError(t, run(id))
	require.Equal(t, 1, deleted)
}
func TestRegistrationRemovalUsesSealedClientToken(t *testing.T) {
	r, _ := newIdentityTestRuntime(t)
	id := "n9e-lan-" + uuid.NewString() + "-0123456789abcdef"
	deleted := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/realms/test/protocol/openid-connect/token":
			w.Write([]byte(`{"access_token":"service","expires_in":60}`))
		case "/realms/test/clients-registrations/default":
			var data map[string]any
			json.NewDecoder(req.Body).Decode(&data)
			data["registrationAccessToken"] = "registration-token"
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(data)
		case "/realms/test/clients-registrations/default/" + id:
			assert.Equal(t, http.MethodDelete, req.Method)
			assert.Equal(t, "Bearer registration-token", req.Header.Get("Authorization"))
			deleted++
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected provider path %s", req.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer provider.Close()
	r.cfg.Issuer = provider.URL + "/realms/test"
	r.directory = &keycloakDirectory{cfg: r.cfg, client: provider.Client()}
	secret, err := r.NewSiteClientSecret(id)
	require.NoError(t, err)
	var registration string
	require.NoError(t, r.RegisterSiteClient(t.Context(), id, "test", []string{"https://site.invalid/callback"}, secret, SiteClientOptions{RegistrationSaved: func(s string) error { registration = s; return nil }}))
	require.NotEmpty(t, registration)
	require.NotContains(t, registration, "registration-token")
	require.ErrorIs(t, r.RemoveSiteClient(t.Context(), r.cfg.Issuer, id, secret, "corrupt"), ErrSiteClientConflict)
	require.Zero(t, deleted)
	require.NoError(t, r.RemoveSiteClient(t.Context(), r.cfg.Issuer, id, secret, registration))
	require.Equal(t, 1, deleted)
}

func TestLegacyClientRemovalRequiresOriginalSecretAndExactID(t *testing.T) {
	id := "gva-site-gateway-" + uuid.NewString()
	internalID := uuid.NewString()
	r, _ := newIdentityTestRuntime(t)
	const adminPath = "/admin/realms/test/clients"
	deleted := 0
	matchID, matchSecret, permitted := false, false, false
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/realms/test/protocol/openid-connect/token":
			w.Write([]byte(`{"access_token":"service","expires_in":60}`))
		case adminPath:
			assert.Equal(t, http.MethodGet, req.Method)
			assert.Equal(t, id, req.URL.Query().Get("clientId"))
			resultID := id
			if !matchID {
				resultID += "-other"
			}
			json.NewEncoder(w).Encode([]map[string]string{{"id": internalID, "clientId": resultID}})
		case "/realms/test/protocol/openid-connect/token/introspect":
			client, _, ok := req.BasicAuth()
			assert.True(t, ok)
			assert.Equal(t, id, client)
			if !matchSecret {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`{"active":false}`))
		case adminPath + "/" + internalID:
			assert.Equal(t, http.MethodDelete, req.Method)
			if !permitted {
				w.WriteHeader(403)
				return
			}
			deleted++
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected provider path %s", req.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer provider.Close()
	r.cfg.Issuer = provider.URL + "/realms/test"
	r.directory = &keycloakDirectory{cfg: r.cfg, client: provider.Client()}
	secret, err := r.NewSiteClientSecret(id)
	require.NoError(t, err)
	remove := func() error { return r.RemoveSiteClient(t.Context(), r.cfg.Issuer, id, secret, "") }
	require.ErrorIs(t, remove(), ErrSiteClientConflict)
	matchID = true
	require.ErrorIs(t, remove(), ErrSiteClientConflict)
	matchSecret = true
	require.ErrorIs(t, remove(), ErrRemovalPermission)
	require.Zero(t, deleted)
	permitted = true
	require.NoError(t, remove())
	require.Equal(t, 1, deleted)
}
