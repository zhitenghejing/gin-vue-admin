package system

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	model "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const customerDirectoryPath = "/admin/realms/test/users"

func customerKeycloakRuntime(t *testing.T, handle http.HandlerFunc) *identityRuntime {
	t.Helper()
	r, _ := newIdentityTestRuntime(t)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/realms/test/protocol/openid-connect/token" {
			assert.Equal(t, http.MethodPost, req.Method)
			assert.NoError(t, req.ParseForm())
			assert.Equal(t, "client_credentials", req.PostForm.Get("grant_type"))
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "directory-test-token", "expires_in": 60})
			return
		}
		assert.Equal(t, "Bearer directory-test-token", req.Header.Get("Authorization"))
		handle(w, req)
	}))
	t.Cleanup(provider.Close)
	r.cfg.Issuer = provider.URL + "/realms/test"
	r.directory = &keycloakDirectory{cfg: r.cfg, client: provider.Client()}
	return r
}

func TestCustomerEmployeeTemporaryPasswordLifecycle(t *testing.T) {
	ctx := context.Background()
	const initialPassword = "SomeTemporary1!"
	const replacementPassword = "Replacement2$"
	const subject = "customer-subject"
	data := CustomerEmployeeIdentityInput{
		BusinessID: "request-123", Username: "customer", FirstName: "F", LastName: "L",
		Password: initialPassword,
	}
	var mu sync.Mutex
	var account directoryUser
	var calls []string
	r := customerKeycloakRuntime(t, func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, req.Method+" "+req.URL.Path)
		switch req.Method + " " + req.URL.Path {
		case "GET " + customerDirectoryPath:
			assert.Equal(t, data.Username, req.URL.Query().Get("username"))
			assert.Equal(t, "true", req.URL.Query().Get("exact"))
			assert.Equal(t, "false", req.URL.Query().Get("briefRepresentation"))
			matches := []directoryUser{}
			if account.ID != "" {
				matches = append(matches, account)
			}
			_ = json.NewEncoder(w).Encode(matches)
		case "POST " + customerDirectoryPath:
			assert.Empty(t, account.ID)
			var submitted directoryUser
			assert.NoError(t, json.NewDecoder(req.Body).Decode(&submitted))
			assert.False(t, submitted.Enabled)
			assert.False(t, submitted.EmailVerified)
			assert.Empty(t, submitted.Email)
			assert.Equal(t, []string{"UPDATE_PASSWORD"}, submitted.RequiredActions)
			assert.Equal(t, map[string][]string{customerBusinessIDAttribute: {data.BusinessID}}, submitted.Attributes)
			assert.Equal(t, []directoryCredential{{Type: "password", Value: initialPassword, Temporary: true}}, submitted.Credentials)
			account = submitted
			account.ID = subject
			account.Credentials = nil
			w.Header().Set("Location", customerDirectoryPath+"/"+subject)
			w.WriteHeader(http.StatusCreated)
		case "GET " + customerDirectoryPath + "/" + subject:
			_ = json.NewEncoder(w).Encode(account)
		case "PUT " + customerDirectoryPath + "/" + subject:
			var update map[string]bool
			assert.NoError(t, json.NewDecoder(req.Body).Decode(&update))
			assert.Equal(t, map[string]bool{"enabled": true}, update)
			account.Enabled = true
			w.WriteHeader(http.StatusNoContent)
		case "PUT " + customerDirectoryPath + "/" + subject + "/reset-password":
			var credential directoryCredential
			assert.NoError(t, json.NewDecoder(req.Body).Decode(&credential))
			assert.Equal(t, directoryCredential{Type: "password", Value: replacementPassword, Temporary: true}, credential)
			w.WriteHeader(http.StatusNoContent)
		case "POST " + customerDirectoryPath + "/" + subject + "/logout":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected Keycloak request %s %s", req.Method, req.URL.Path)
			http.NotFound(w, req)
		}
	})

	created, err := r.PrepareCustomerEmployee(ctx, data)
	require.NoError(t, err)
	require.Equal(t, CustomerEmployeeIdentity{Issuer: r.cfg.Issuer, Subject: subject, Created: true}, created)

	retry := data
	retry.Password = "DifferentCredential3#"
	recovered, err := r.PrepareCustomerEmployee(ctx, retry)
	require.NoError(t, err)
	require.Equal(t, CustomerEmployeeIdentity{Issuer: r.cfg.Issuer, Subject: subject}, recovered)
	require.NoError(t, r.db.Transaction(func(tx *gorm.DB) error {
		return ReserveCustomerEmployeeIdentity(tx, created.Issuer, created.Subject)
	}))
	err = r.EnableCustomerEmployee(ctx, "some-other-request", created.Issuer, created.Subject)
	require.ErrorIs(t, err, ErrCustomerIdentityConflict)
	require.NoError(t, r.EnableCustomerEmployee(ctx, data.BusinessID, created.Issuer, created.Subject))
	require.NoError(t, r.EnableCustomerEmployee(ctx, data.BusinessID, created.Issuer, created.Subject))
	active, err := r.PrepareCustomerEmployee(ctx, retry)
	require.NoError(t, err)
	require.Equal(t, CustomerEmployeeIdentity{Issuer: r.cfg.Issuer, Subject: subject, Enabled: true}, active)

	sqlDB, err := r.db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, r.db.Transaction(func(tx *gorm.DB) error {
		return r.ResetCustomerEmployeePassword(ctx, tx, active.Issuer, active.Subject, replacementPassword)
	}))
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{
		"GET " + customerDirectoryPath, "POST " + customerDirectoryPath, "GET " + customerDirectoryPath,
		"GET " + customerDirectoryPath + "/" + subject,
		"GET " + customerDirectoryPath + "/" + subject, "PUT " + customerDirectoryPath + "/" + subject,
		"GET " + customerDirectoryPath + "/" + subject, "GET " + customerDirectoryPath,
		"GET " + customerDirectoryPath + "/" + subject, "PUT " + customerDirectoryPath + "/" + subject + "/reset-password",
		"POST " + customerDirectoryPath + "/" + subject + "/logout",
	}, calls)
}

func TestCustomerEmployeePrepareRecoversAmbiguousResultWithoutChangingPassword(t *testing.T) {
	ctx := context.Background()
	data := CustomerEmployeeIdentityInput{BusinessID: "one-request", Username: "customer", FirstName: "F", LastName: "L", Password: "TemporaryTest1!"}
	var account directoryUser
	var mu sync.Mutex
	r := customerKeycloakRuntime(t, func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method + " " + req.URL.Path {
		case "GET " + customerDirectoryPath:
			matches := []directoryUser{}
			if account.ID != "" {
				matches = append(matches, account)
			}
			_ = json.NewEncoder(w).Encode(matches)
		case "POST " + customerDirectoryPath:
			assert.Empty(t, account.ID)
			assert.NoError(t, json.NewDecoder(req.Body).Decode(&account))
			account.ID = "remote-existing"
			account.Credentials = nil
			// The response does not prove whether the directory committed the write.
			http.Error(w, "sensitive provider body", http.StatusBadGateway)
		default:
			t.Errorf("unexpected Keycloak request %s %s", req.Method, req.URL.Path)
			http.NotFound(w, req)
		}
	})
	recovered, err := r.PrepareCustomerEmployee(ctx, data)
	require.NoError(t, err)
	require.Equal(t, CustomerEmployeeIdentity{Issuer: r.cfg.Issuer, Subject: "remote-existing"}, recovered)
	data.BusinessID = "another-customer-request"
	_, err = r.PrepareCustomerEmployee(ctx, data)
	require.ErrorIs(t, err, ErrIdentityUsernameTaken)
}

func TestCustomerEmployeePrepareReportsUsernameConflictDuringCreate(t *testing.T) {
	ctx := context.Background()
	const providerBody = "private conflict details"
	r := customerKeycloakRuntime(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.Path {
		case "GET " + customerDirectoryPath:
			_ = json.NewEncoder(w).Encode([]directoryUser{})
		case "POST " + customerDirectoryPath:
			http.Error(w, providerBody, http.StatusConflict)
		default:
			t.Errorf("unexpected Keycloak request %s %s", req.Method, req.URL.Path)
			http.NotFound(w, req)
		}
	})

	data := CustomerEmployeeIdentityInput{BusinessID: "one-request", Username: "customer", FirstName: "F", LastName: "L", Password: "TemporaryTest1!"}
	identity, err := r.PrepareCustomerEmployee(ctx, data)
	require.ErrorIs(t, err, ErrIdentityUsernameTaken)
	require.NotContains(t, err.Error(), providerBody)
	require.Empty(t, identity)
}

func TestCustomerEmployeeDirectoryErrorsDoNotExposeProviderBody(t *testing.T) {
	ctx := context.Background()
	const providerError = "provider error with private details"
	r := customerKeycloakRuntime(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.Path {
		case "GET " + customerDirectoryPath:
			_ = json.NewEncoder(w).Encode([]directoryUser{})
		case "POST " + customerDirectoryPath, "PUT " + customerDirectoryPath + "/customer/reset-password":
			http.Error(w, providerError, http.StatusBadRequest)
		case "GET " + customerDirectoryPath + "/customer":
			_ = json.NewEncoder(w).Encode(directoryUser{ID: "customer", Enabled: true})
		default:
			t.Errorf("unexpected Keycloak request %s %s", req.Method, req.URL.Path)
			http.NotFound(w, req)
		}
	})

	data := CustomerEmployeeIdentityInput{BusinessID: "one-request", Username: "customer", FirstName: "F", LastName: "L", Password: "TemporaryTest1!"}
	_, err := r.PrepareCustomerEmployee(ctx, data)
	require.ErrorIs(t, err, ErrCustomerProfileRejected)
	require.NotContains(t, err.Error(), providerError)
	require.NoError(t, r.db.Transaction(func(tx *gorm.DB) error {
		return ReserveCustomerEmployeeIdentity(tx, r.cfg.Issuer, "customer")
	}))
	err = r.ResetCustomerEmployeePassword(ctx, r.db.WithContext(ctx), r.cfg.Issuer, "customer", data.Password)
	require.ErrorIs(t, err, ErrCustomerPasswordRejected)
	require.NotContains(t, err.Error(), providerError)

	require.NoError(t, r.db.Create(&model.IdentityAccount{Issuer: r.cfg.Issuer, Subject: "company", AdminUserID: 10}).Error)
	err = r.ResetCustomerEmployeePassword(ctx, r.db.WithContext(ctx), r.cfg.Issuer, "company", data.Password)
	require.ErrorIs(t, err, ErrCustomerIdentityConflict)
}

func TestCustomerEmployeeIdentityCannotBecomeACompanyAccount(t *testing.T) {
	r, directory := newIdentityTestRuntime(t)
	r.cfg.AutoProvision = true
	ctx := context.Background()
	staff := model.SysUser{Username: "staff", AuthorityId: 17, Enable: 1}
	require.NoError(t, r.db.Create(&staff).Error)

	require.NoError(t, r.db.Transaction(func(tx *gorm.DB) error {
		return ReserveCustomerEmployeeIdentity(tx, r.cfg.Issuer, "reserved")
	}))
	require.NoError(t, r.db.Exec("CREATE TABLE site_control_people (kind text, issuer text, subject text)").Error)
	require.NoError(t, r.db.Table("site_control_people").Create(map[string]any{
		"kind": "employee", "issuer": r.cfg.Issuer, "subject": "legacy",
	}).Error)
	directory.users["reserved"] = directoryUser{ID: "reserved", Enabled: true}
	directory.users["legacy"] = directoryUser{ID: "legacy", Enabled: true}
	directory.users["marked"] = directoryUser{ID: "marked", Enabled: true, Attributes: map[string][]string{customerBusinessIDAttribute: {"request"}}}
	for _, subject := range []string{"reserved", "legacy", "marked"} {
		require.ErrorIs(t, r.BindAdmin(ctx, staff.ID, subject), ErrIdentityDenied)
		_, err := r.ensureAdminAccount(ctx, directory.users[subject])
		require.ErrorIs(t, err, ErrIdentityDenied)
	}

	directory.users["staff"] = directoryUser{ID: "staff", Enabled: true}
	require.NoError(t, r.BindAdmin(ctx, staff.ID, "staff"))
	require.ErrorIs(t, r.db.Transaction(func(tx *gorm.DB) error {
		return ReserveCustomerEmployeeIdentity(tx, r.cfg.Issuer, "staff")
	}), ErrCustomerIdentityConflict)
	account, err := r.ensureAdminAccount(ctx, directory.users["staff"])
	require.NoError(t, err)
	require.Equal(t, staff.ID, account.AdminUserID)
	require.False(t, account.CustomerEmployee)
}
