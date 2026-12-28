package sitecontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Single-destination fixtures also assert that no unexpected peer was reserved.
func (s Service) claimCall(ctx context.Context, id string, now time.Time) (callRequest, error) {
	calls, err := s.claimCalls(ctx, id, now)
	if err != nil || len(calls) == 0 {
		return callRequest{}, err
	}
	if len(calls) != 1 {
		return callRequest{}, ErrConflict
	}
	return calls[0], nil
}

func testPolicy(id string) onCallPolicy {
	return onCallPolicy{TenantID: id, Enabled: true, TimeoutSeconds: 60, Shifts: []onCallShift{{
		Days: []int{1, 2, 3, 4, 5, 6, 7}, Start: "00:00", End: "00:00",
		Contacts: []onCallContact{{Name: "主班", Phone: "13800000001"}, {Name: "备班", Phone: "+8613800000002"}},
	}}}
}

func TestOnCallShiftBoundaries(t *testing.T) {
	p := testPolicy(uuid.NewString())
	require.NoError(t, p.validate())
	shift := &p.Shifts[0]
	shift.Days = []int{7}
	shift.Start, shift.End = "22:00", "08:00"
	require.NoError(t, p.validate())
	sunday := time.Date(2026, 12, 20, 14, 0, 0, 0, time.UTC)
	require.Equal(t, -1, p.shiftAt(sunday.Add(-time.Second)))
	require.Equal(t, 0, p.shiftAt(sunday))
	require.Equal(t, 0, p.shiftAt(sunday.Add(9*time.Hour)))
	require.Equal(t, -1, p.shiftAt(sunday.Add(10*time.Hour)))
	p.Shifts = append(p.Shifts, onCallShift{Days: []int{1}, Start: "07:59", End: "09:00", Contacts: shift.Contacts})
	require.ErrorIs(t, p.validate(), ErrInvalid)
	p.Shifts[1].Start = "08:00"
	require.NoError(t, p.validate())
	p.Shifts[1].Contacts[1].Phone = p.Shifts[1].Contacts[0].Phone
	require.ErrorIs(t, p.validate(), ErrInvalid)
	p.Shifts[1].Contacts[1].Phone = "bad"
	require.ErrorIs(t, p.validate(), ErrInvalid)
}

func testOnCall(t *testing.T) (Service, onCallPolicy, alertMessage) {
	t.Helper()
	s := openService(t)
	ctx := context.Background()
	tenant, err := s.SaveTenant(ctx, 1, Tenant{Name: "测试医院"})
	require.NoError(t, err)
	p := testPolicy(tenant.ID)
	require.ErrorIs(t, s.saveOnCall(ctx, 1, p), ErrUnavailable)
	s.onCall = &callGateway{CallbackToken: strings.Repeat("b", 32)}
	require.NoError(t, s.saveOnCall(ctx, 1, p))
	require.ErrorIs(t, s.saveOnCall(ctx, 1, p), ErrConflict)
	settings, err := s.onCallSettings(ctx)
	require.NoError(t, err)
	require.Len(t, settings.Policies, 1)
	row, err := (nightingaleAlert{ID: 1, RuleName: "磁盘故障", TriggerTime: time.Now().Unix(), Severity: 1}).message(uuid.NewString(), tenant)
	require.NoError(t, err)
	return s, settings.Policies[0], row
}

func loadCallAlert(t *testing.T, s Service, id string) alertMessage {
	t.Helper()
	var row alertMessage
	require.NoError(t, s.DB.First(&row, "id = ?", id).Error)
	return row
}

func TestOnCallHTTPSDispatchAndKeyConfirmation(t *testing.T) {
	s, p, row := testOnCall(t)
	ctx := context.Background()
	calls := make(chan callRequest, 3)
	gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call callRequest
		if json.NewDecoder(r.Body).Decode(&call) != nil || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("a", 32) || r.Header.Get("Idempotency-Key") != call.CallID {
			t.Error("invalid outbound request")
		}
		calls <- call
		w.WriteHeader(202)
	}))
	defer gateway.Close()
	config := filepath.Join(t.TempDir(), "config.json")
	raw, _ := json.Marshal(callGateway{Endpoint: gateway.URL, Token: strings.Repeat("a", 32), CallbackURL: "https://gva.invalid/api/site-control/alerts/oncall/callback", CallbackToken: s.onCall.CallbackToken})
	require.NoError(t, os.WriteFile(config, raw, 0600))
	var err error
	s.onCall, err = loadCallGateway(config)
	require.NoError(t, err)
	s.onCall.client.Transport = gateway.Client().Transport
	api := API{service: s}
	engine := gin.New()
	engine.POST("/callback", api.onCallCallback)
	callback := func(call callRequest, event, digit, token string) int {
		body, _ := json.Marshal(callEvent{AlertID: call.AlertID, CallID: call.CallID, Event: event, Digit: digit})
		req := httptest.NewRequest("POST", "/callback", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec.Code
	}
	require.NoError(t, s.saveAlert(ctx, row))
	require.NoError(t, s.dispatchCall(ctx, row.ID))
	duplicate := row
	duplicate.ID = uuid.NewString()
	require.NoError(t, s.saveAlert(ctx, duplicate))
	require.NoError(t, s.dispatchCall(ctx, row.ID))
	require.Len(t, calls, 1)
	call := <-calls
	require.Equal(t, p.Shifts[0].Contacts[0].Phone, call.Phone)
	require.Equal(t, "1", call.ConfirmKey)
	require.Equal(t, s.onCall.CallbackURL, call.CallbackURL)
	token := s.onCall.CallbackToken
	require.Equal(t, 401, callback(call, "dtmf", "1", s.onCall.Token))
	require.Equal(t, 400, callback(call, "dtmf", "2", token))
	require.Equal(t, 204, callback(call, "no_answer", "", token))
	require.Equal(t, 204, callback(call, "no_answer", "", token))
	require.NoError(t, s.dispatchCall(ctx, row.ID))
	require.Len(t, calls, 1)
	next := <-calls
	require.Equal(t, p.Shifts[0].Contacts[1].Phone, next.Phone)
	require.Equal(t, 204, callback(call, "dtmf", "1", token))
	require.Equal(t, 204, callback(next, "answered", "", token))
	require.Equal(t, "waiting", loadCallAlert(t, s, row.ID).CallStatus)
	require.Equal(t, 204, callback(next, "dtmf", "1", token))
	require.Equal(t, 204, callback(next, "hangup", "", token))
	result := loadCallAlert(t, s, row.ID)
	require.Equal(t, "confirmed", result.CallStatus)
	require.Nil(t, result.CallDue)
	require.Equal(t, "no_answer", result.Calls[0].Result)
	require.Equal(t, "confirmed", result.Calls[1].Result)
	encoded, _ := json.Marshal(result)
	require.NotContains(t, string(encoded), call.Phone)
	require.NotContains(t, string(encoded), next.Phone)
}

func TestOnCallStopsAndTimeouts(t *testing.T) {
	for _, action := range []string{"recovery", "handled", "disabled", "timeout", "severity", "expired", "otherTenant"} {
		t.Run(action, func(t *testing.T) {
			s, p, row := testOnCall(t)
			ctx := context.Background()
			if action == "severity" {
				row.Severity = 2
			}
			if action == "otherTenant" {
				row.TenantID = uuid.NewString()
			}
			require.NoError(t, s.saveAlert(ctx, row))
			now := time.Now().UTC().Add(time.Second)
			if action == "expired" {
				now = now.Add(time.Hour)
			}
			call, err := s.claimCall(ctx, row.ID, now)
			require.NoError(t, err)
			if action == "severity" || action == "otherTenant" || action == "expired" {
				require.Empty(t, call.CallID)
				require.Nil(t, loadCallAlert(t, s, row.ID).CallDue)
				return
			}
			require.NotEmpty(t, call.CallID)
			switch action {
			case "recovery":
				recovery := now.Unix()
				row.RecoveredAt = &recovery
				row.ID = uuid.NewString()
				require.NoError(t, s.saveAlert(ctx, row))
			case "handled":
				require.NoError(t, s.handleAlert(ctx, 1, "管理员", alertHandling{ID: row.ID, Handling: "已接管"}))
			case "disabled":
				p.Enabled = false
				require.NoError(t, s.saveOnCall(ctx, 1, p))
			case "timeout":
				require.NoError(t, s.callResult(ctx, callEvent{AlertID: row.ID, CallID: call.CallID, Event: "answered"}, now))
				second, err := s.claimCall(ctx, row.ID, now.Add(time.Minute))
				require.NoError(t, err)
				require.NotEmpty(t, second.CallID)
				require.Equal(t, "timeout", loadCallAlert(t, s, row.ID).Calls[0].Result)
			}
			end, err := s.claimCall(ctx, call.AlertID, now.Add(2*time.Minute))
			require.NoError(t, err)
			require.Empty(t, end.CallID)
			result := loadCallAlert(t, s, call.AlertID)
			require.Nil(t, result.CallDue)
			if action == "timeout" {
				require.Equal(t, "exhausted", result.CallStatus)
			} else {
				require.Equal(t, "stopped", result.CallStatus)
			}
		})
	}
}

func TestOnCallOnlyOperatorsMayReadAndUpdateNumbers(t *testing.T) {
	s, p, _ := testOnCall(t)
	admin := dispatchAccount(t, s, "operator", dispatchAccountOptions{})
	other := dispatchAccount(t, s, "other", dispatchAccountOptions{})
	api := API{service: s, admins: operatorPolicy{users: map[uint]bool{admin.ID: true}}}
	p.IncludeWarnings = true
	body, err := json.Marshal(p)
	require.NoError(t, err)
	for _, actor := range []Actor{other, admin} {
		for _, method := range []string{"GET", "POST"} {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(method, "/alerts/oncall", bytes.NewReader(body))
			c.Set("claims", &request.CustomClaims{BaseClaims: request.BaseClaims{ID: actor.ID, AuthorityId: 888}, SessionID: actor.SessionID})
			if method == "GET" {
				api.getOnCall(c)
			} else {
				api.saveOnCall(c)
			}
			require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			var result struct {
				Code int `json:"code"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
			if actor.ID == other.ID {
				require.NotZero(t, result.Code)
				require.NotContains(t, rec.Body.String(), p.Shifts[0].Contacts[0].Phone)
			} else {
				require.Zero(t, result.Code, rec.Body.String())
				if method == "GET" {
					require.Contains(t, rec.Body.String(), p.Shifts[0].Contacts[0].Phone)
				}
			}
		}
	}
}

func TestOnCallGatewayRedirectAndConcurrentReservation(t *testing.T) {
	s, _, row := testOnCall(t)
	ctx := context.Background()
	gateway := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			t.Error("gateway redirect followed")
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer gateway.Close()
	path := filepath.Join(t.TempDir(), "config.json")
	config := callGateway{Endpoint: gateway.URL, CallbackURL: "https://gva.invalid/callback", Token: strings.Repeat("a", 32), CallbackToken: strings.Repeat("a", 32)}
	load := func() error {
		data, err := json.Marshal(config)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, data, 0600))
		s.onCall, err = loadCallGateway(path)
		return err
	}
	require.ErrorIs(t, load(), ErrInvalid)
	config.CallbackToken = strings.Repeat("b", 32)
	config.Endpoint = "http://insecure.invalid"
	require.ErrorIs(t, load(), ErrInvalid)
	config.Endpoint = gateway.URL
	require.NoError(t, load())
	s.onCall.client.Transport = gateway.Client().Transport
	require.NoError(t, s.saveAlert(ctx, row))
	require.NoError(t, s.dispatchCall(ctx, row.ID))
	first := loadCallAlert(t, s, row.ID)
	require.Equal(t, "failed", first.Calls[0].Result)
	now := time.Now().UTC()
	type outcome struct {
		call callRequest
		err  error
	}
	results := make(chan outcome, 2)
	for range 2 {
		go func() { c, err := s.claimCall(ctx, row.ID, now); results <- outcome{c, err} }()
	}
	reserved := 0
	for range 2 {
		result := <-results
		require.NoError(t, result.err)
		if result.call.CallID != "" {
			reserved++
		}
	}
	require.Equal(t, 1, reserved)
}

func TestOnCallIngestResolvesTenantAndIgnoresInjectedPhone(t *testing.T) {
	ctx := t.Context()
	s := openService(t)
	s.onCall = &callGateway{}
	site := newSite(t, s, credentialDigest("agent"), credentialDigest("gateway"))
	cfg := vpnConfigForTest(t, map[string]string{site.ID: "10.253.17.10"})
	token, err := s.issueAlertToken(ctx, cfg, 1, site.ID)
	require.NoError(t, err)
	policy := testPolicy(site.TenantID)
	policy.IncludeWarnings = true
	require.NoError(t, s.saveOnCall(ctx, 1, policy))
	api := API{service: s, vpn: cfg}
	engine := gin.New()
	engine.POST("/ingest", api.ingestAlert)
	body, _ := json.Marshal(map[string]any{
		"incident_id": uuid.NewString(), "severity": 2, "rule_name": "磁盘容量", "trigger_time": time.Now().Unix(),
		"phone": "13900000000", "tenantId": uuid.NewString(),
	})
	for range 2 {
		r := httptest.NewRequest("POST", "/ingest", bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, r)
		require.Equal(t, 204, response.Code)
	}
	var ids []string
	require.NoError(t, s.DB.Model(&alertMessage{}).Where("call_due <= ?", time.Now().UTC()).Pluck("id", &ids).Error)
	require.Len(t, ids, 1)
	require.NoError(t, s.markAlertsRead(ctx, 1, ids))
	call, err := s.claimCall(ctx, ids[0], time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, policy.Shifts[0].Contacts[0].Phone, call.Phone)
}

func TestAdjustOnCallOperatorAndVersion(t *testing.T) {
	s, row := afterService(t)
	admin := dispatchAccount(t, s, "operator", dispatchAccountOptions{})
	other := dispatchAccount(t, s, "viewer", dispatchAccountOptions{})
	api := API{service: s, admins: operatorPolicy{users: map[uint]bool{admin.ID: true}}}
	ref := policyRef{TenantID: row.TenantID, Version: row.CallVersion}
	for _, actor := range []Actor{other, admin, admin} {
		change := map[string]any{"tenantId": ref.TenantID, "version": ref.Version}
		if ref.Version == row.CallVersion {
			change["enabled"] = false
		} else {
			change["exceptions"] = map[string]string{"2027-02-05": "work", "2027-01-31": "holiday"}
		}
		body, err := json.Marshal(change)
		require.NoError(t, err)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/alerts/oncall/adjust", bytes.NewReader(body))
		c.Set("claims", &request.CustomClaims{BaseClaims: request.BaseClaims{ID: actor.ID, AuthorityId: 888}, SessionID: actor.SessionID})
		api.adjustOnCall(c)
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		var result struct {
			Code int       `json:"code"`
			Data policyRef `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
		if actor.ID == other.ID {
			require.NotZero(t, result.Code)
			continue
		}
		require.Zero(t, result.Code, rec.Body.String())
		require.Equal(t, ref.TenantID, result.Data.TenantID)
		require.Equal(t, ref.Version+1, result.Data.Version)
		ref = result.Data
	}
	p, err := findPolicy(s.DB, ref.TenantID)
	require.NoError(t, err)
	require.False(t, p.Enabled)
	require.Len(t, p.AfterHours.Exceptions, 2)
}
