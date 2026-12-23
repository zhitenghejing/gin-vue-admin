package sitecontrol

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	identity "github.com/flipped-aurora/gin-vue-admin/server/model/system"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestManualDialSingleDestination(t *testing.T) {
	t.Setenv("GVA_SITE_ALERT_PUBLIC_ORIGIN", "https://dev4.example.test")
	s, p, _ := testOnCall(t)
	ctx := t.Context()
	const callback = "https://manual.example.org/test/"
	var count atomic.Int32
	replies := make(chan string, 2)
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		q := readCall123POST(t, r, callback)
		if q["dst"] != "00000001002" || q["ttscontent"] != "test voice" || q["entid"] != "account" || q["passid"] != "test-only" || q["callid"] != "caller" {
			t.Error("unexpected destination or message")
		}
		fmt.Fprint(w, <-replies)
	}))
	defer endpoint.Close()
	defer close(replies)
	s.onCall = &callGateway{Provider: call123, Endpoint: endpoint.URL, client: endpoint.Client()}
	input := testDialInput{policyRef: policyRef{p.TenantID, p.Version}, RequestID: uuid.NewString(), Phone: "00000001002"}
	_, err := s.dialTest(ctx, 1, input)
	require.ErrorIs(t, err, ErrInvalid)
	input.ConfirmRealCall = true
	_, err = s.dialTest(ctx, 1, input)
	require.ErrorIs(t, err, ErrInvalid)
	input.Gateway = &customerGateway{Endpoint: endpoint.URL, EntID: "account", CallerID: "caller", TTSContent: "test voice", Callback: callback}
	input.GatewayPassword = "test-only"
	for i, tc := range []struct{ answer, result string }{
		{"No", "No"}, {"Yes", "Yes"}, {"Answer_Fail", "answer_fail"}, {"", "time_out"},
	} {
		item, err := s.dialTest(ctx, 1, input)
		require.NoError(t, err)
		require.Equal(t, "calling", item.Result)
		require.Regexp(t, "^"+item.StartedAt.In(beijing).Format("20060102150405")+"[A-Z]{6}$", item.CSID)
		require.Equal(t, "****1002", item.MaskedPhone)
		previous, err := s.dialTest(ctx, 1, input)
		require.NoError(t, err)
		require.Equal(t, item.ID, previous.ID)
		input.RequestID = uuid.NewString()
		_, err = s.dialTest(ctx, 1, input)
		require.ErrorIs(t, err, ErrInvalid)
		replies <- "ok"
		if tc.result == "time_out" {
			require.NoError(t, s.expireReceipts(ctx, item.StartedAt.Add(call123Timeout)))
		} else {
			require.NoError(t, reply(t, s, item.CSID, tc.answer, time.Now()))
		}
		require.Eventually(t, func() bool {
			out, err := s.testDials(ctx, p.TenantID)
			return err == nil && len(out) == i+1 && out[0].Submit == "HTTP 200" && out[0].Result == tc.result && out[0].FinishedAt != nil
		}, 3*time.Second, 10*time.Millisecond)
		require.Equal(t, int32(i+1), count.Load())
	}
	history, err := s.testDials(ctx, uuid.NewString())
	require.NoError(t, err)
	require.Empty(t, history)
	var alarms int64
	require.NoError(t, s.DB.Model(&alertMessage{}).Count(&alarms).Error)
	require.Zero(t, alarms)
}

func TestManualDialPreviewNeedsExplicitRealGateway(t *testing.T) {
	t.Setenv("GVA_SITE_ALERT_PUBLIC_ORIGIN", "https://dev4.example.test")
	t.Setenv("GVA_PREVIEW_BUILD_ID", "isolated")
	s := Service{}
	input := testDialInput{}
	_, err := s.testGateway(input, onCallPolicy{})
	require.ErrorIs(t, err, ErrInvalid)
	input.Gateway = &customerGateway{Endpoint: call123HTTP, EntID: "company", CallerID: "caller"}
	_, err = s.testGateway(input, onCallPolicy{})
	require.ErrorIs(t, err, ErrInvalid)
	input.GatewayPassword = "dummy"
	g, err := s.testGateway(input, onCallPolicy{})
	require.NoError(t, err)
	require.Equal(t, call123, g.provider())
	require.NotNil(t, g.client)
	require.Nil(t, s.onCall)
	// The dialog sends the displayed default explicitly, including the literal '!'.
	input.Gateway.Callback = "https://dev4.example.test/oncall123/callback/companyPhone!notice.act"
	g, err = s.testGateway(input, onCallPolicy{})
	require.NoError(t, err)
	require.Equal(t, input.Gateway.Callback, g.CallbackURL)
	for _, invalid := range []string{"https://localhost" + callbackPath, "https://127.0.0.1" + callbackPath, "https://example.org/%2F" + callbackPath, "https://example.org/" + strings.Repeat("a", 1000) + callbackPath} {
		input.Gateway.Callback = invalid
		_, err = s.testGateway(input, onCallPolicy{})
		require.ErrorIs(t, err, ErrInvalid)
	}
	input.Gateway.Callback = ""
	input.Gateway.Endpoint = "https://127.0.0.1"
	_, err = s.testGateway(input, onCallPolicy{})
	require.ErrorIs(t, err, ErrInvalid)
}

func TestOnCallDeleteStopsFutureCalls(t *testing.T) {
	s, row := afterService(t)
	p, err := findPolicy(s.DB, row.TenantID)
	require.NoError(t, err)
	ctx := t.Context()
	first, err := s.claimCall(ctx, row.ID, row.CallDue.Add(time.Second))
	require.NoError(t, err)
	require.NotEmpty(t, first.CallID)
	require.NoError(t, reply(t, s, first.CSID, "No", row.CallDue.Add(2*time.Second)))
	ref := policyRef{p.TenantID, p.Version}
	require.ErrorIs(t, s.deletePolicy(ctx, 1, policyRef{p.TenantID, p.Version + 1}), ErrConflict)
	require.NotNil(t, loadCallAlert(t, s, row.ID).CallDue)
	require.NoError(t, s.deletePolicy(ctx, 1, ref))
	stored := loadCallAlert(t, s, row.ID)
	require.Equal(t, "stopped", stored.CallStatus)
	require.Nil(t, stored.CallDue)
	require.Len(t, stored.Calls, 1)
	missing, err := findPolicy(s.DB, p.TenantID)
	require.NoError(t, err)
	require.Zero(t, missing.Version)
	p.Version = 0
	p.GatewayPassword = "new-password"
	require.NoError(t, s.saveOnCall(ctx, 1, p))
	require.ErrorIs(t, s.deletePolicy(ctx, 1, ref), ErrConflict)
}

func TestOnCallAccountsByCustomer(t *testing.T) {
	s, row := afterService(t)
	ctx := t.Context()
	p, err := findPolicy(s.DB, row.TenantID)
	require.NoError(t, err)
	account := dispatchAccount(t, s, "unlinked", dispatchAccountOptions{unbound: true, noRole: true})
	p.AfterHours.Contacts[0].EngineerID = account.ID
	require.ErrorIs(t, s.saveOnCall(ctx, 1, p), ErrInvalid)
	require.NoError(t, s.SaveCustomerAssignments(ctx, 1, CustomerAssignmentsInput{TenantID: p.TenantID, AdminUserIDs: []uint{account.ID}, ExpectedAdminUserIDs: []uint{}}))
	person := Person{ID: uuid.NewString(), TenantID: p.TenantID, Name: "Customer", Active: true, Kind: Employee, Issuer: testIssuer, Subject: "employee"}
	require.NoError(t, s.DB.Create(&person).Error)
	opening := EmployeeOpening{EmployeeBasics: EmployeeBasics{ID: person.ID, TenantID: p.TenantID, Username: "staff", Phone: "000 0000 1009"}, State: openingReady, Issuer: testIssuer, Subject: person.Subject}
	require.NoError(t, s.DB.Create(&opening).Error)
	p.AfterHours.Contacts[1] = onCallContact{EmployeeID: person.ID}
	require.NoError(t, s.saveOnCall(ctx, 1, p))
	p, err = findPolicy(s.DB, p.TenantID)
	require.NoError(t, err)
	require.Equal(t, "00000001009", p.AfterHours.Contacts[1].Phone)
	list, err := s.onCallEngineers(s.DB)
	require.NoError(t, err)
	require.Len(t, list, 2)
	data, err := json.Marshal(list)
	require.NoError(t, err)
	require.Contains(t, string(data), person.ID)
	for _, c := range p.AfterHours.Contacts[:2] {
		_, err := contactAccount(s.DB, uuid.NewString(), c)
		require.ErrorIs(t, err, ErrDenied)
	}
	row.ID = uuid.NewString()
	row.CallDue = nil
	row.EventKey = "2"
	require.NoError(t, s.saveAlert(ctx, row))
	require.NoError(t, s.DB.Model(&person).Update("active", false).Error)
	require.ErrorIs(t, s.saveOnCall(ctx, 1, p), ErrInvalid)
	require.NoError(t, s.DB.Model(&identity.SysUser{}).Where("id = ?", account.ID).Update("enable", 2).Error)
	list, err = s.onCallEngineers(s.DB)
	require.NoError(t, err)
	require.Empty(t, list)
	disabled := loadCallAlert(t, s, row.ID)
	require.NotNil(t, disabled.CallDue)
	call, err := s.claimCall(ctx, row.ID, disabled.CallDue.Add(time.Second))
	require.NoError(t, err)
	require.Empty(t, call.CallID)
	require.Equal(t, "pending", loadCallAlert(t, s, row.ID).CallStatus)
	next, err := s.claimCall(ctx, row.ID, disabled.CallDue.Add(2*time.Second))
	require.NoError(t, err)
	require.Empty(t, next.CallID)
	third, err := s.claimCall(ctx, row.ID, disabled.CallDue.Add(3*time.Second))
	require.NoError(t, err)
	require.Equal(t, 3, third.Level)
	require.Equal(t, "contact_inactive", loadCallAlert(t, s, row.ID).Calls[0].Result)
}
