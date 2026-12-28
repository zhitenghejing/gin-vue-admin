package sitecontrol

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func reply(t *testing.T, s Service, id, raw string, now time.Time) error {
	t.Helper()
	return s.finishReceipt(t.Context(), id, raw, now)
}

func TestCall123ExactDeadlineAndEscalation(t *testing.T) {
	s, base := afterService(t)
	row := levelAlarm(t, s, base, levelContacts())
	ctx := t.Context()
	now := *row.CallDue
	calls, err := s.claimCalls(ctx, row.ID, now)
	require.NoError(t, err)
	require.Len(t, calls, 2)
	a, b := calls[0].CSID, calls[1].CSID
	require.NotEqual(t, a, b)
	for _, id := range []string{a, b} {
		require.Regexp(t, "^"+now.In(beijing).Format("20060102150405")+"[A-Z]{6}$", id)
	}
	until := now.Add(5 * time.Minute)
	require.ErrorIs(t, reply(t, s, a, "Yes", now.Add(-time.Nanosecond)), ErrInvalid)
	require.NoError(t, reply(t, s, a, "No", until.Add(-time.Nanosecond)))
	require.NoError(t, reply(t, s, a, "No", until.Add(-time.Nanosecond)))
	require.ErrorIs(t, reply(t, s, a, "Yes", until.Add(-time.Nanosecond)), ErrConflict)
	require.ErrorIs(t, reply(t, s, a, "No", until), errReceiptExpired)
	core, logs := observer.New(zap.InfoLevel)
	t.Cleanup(zap.ReplaceGlobals(zap.New(core)))
	require.NoError(t, s.expireReceipts(ctx, until.Add(-time.Nanosecond)))
	require.Equal(t, "waiting", loadCallAlert(t, s, row.ID).CallStatus)
	require.ErrorIs(t, reply(t, s, b, "Yes", until), errReceiptExpired)
	require.ErrorIs(t, reply(t, s, b, "Answer_Fail", until.Add(time.Second)), errReceiptExpired)
	require.NoError(t, s.expireReceipts(ctx, until.Add(time.Second)))
	timeouts := logs.FilterMessage("call123.timeout").All()
	require.Len(t, timeouts, 1)
	require.Equal(t, receiptRef(b), timeouts[0].ContextMap()["csidRef"])
	var stored callReceipt
	require.NoError(t, s.DB.First(&stored, "csid = ?", b).Error)
	require.Equal(t, "time_out", stored.Status)
	require.Empty(t, stored.Answer)
	first := loadCallAlert(t, s, row.ID)
	require.Equal(t, "pending", first.CallStatus)
	require.Empty(t, first.HandlerName)
	require.Equal(t, "time_out", first.Calls[1].Result)
	require.Equal(t, "unconfirmed", first.Calls[0].Result)
	next, err := s.claimCalls(ctx, row.ID, until)
	require.NoError(t, err)
	require.Len(t, next, 2)
	require.Equal(t, 2, next[0].Level)
	require.NotEqual(t, a, next[0].CSID)
	duplicate, err := s.claimCalls(ctx, row.ID, until)
	require.NoError(t, err)
	require.Empty(t, duplicate)
	require.NoError(t, reply(t, s, next[1].CSID, "Yes", until.Add(time.Second)))
	require.NoError(t, s.expireReceipts(ctx, until.Add(5*time.Minute)))
	final := loadCallAlert(t, s, row.ID)
	require.Nil(t, final.CallDue)
	require.Equal(t, "confirmed", final.CallStatus)
	require.Equal(t, "C", final.HandlerName)
	require.Nil(t, final.HandledAt)
	require.Nil(t, final.RecoveredAt)
	require.Equal(t, "time_out", final.Calls[2].Result)
	require.True(t, final.Calls[3].Assigned)
}

func TestCall123CallbackHTTP(t *testing.T) {
	s, base := afterService(t)
	ctx := t.Context()
	row := levelAlarm(t, s, base, levelContacts())
	now := time.Now().UTC().Add(-time.Second)
	require.NoError(t, s.DB.Model(&row).Update("call_due", now).Error)
	calls, err := s.claimCalls(ctx, row.ID, now)
	require.NoError(t, err)
	require.Len(t, calls, 2)
	engine := gin.New()
	API{service: s}.registerCall123Callback(engine)

	core, logs := observer.New(zap.InfoLevel)
	t.Cleanup(zap.ReplaceGlobals(zap.New(core)))
	handler := WithCall123CallbackLog(engine)
	last := func(reason string) map[string]any {
		t.Helper()
		entries := logs.FilterMessage("call123.callback").TakeAll()
		require.NotEmpty(t, entries)
		fields := entries[len(entries)-1].ContextMap()
		require.Equal(t, reason, fields["reason"])
		return fields
	}
	const path = "/oncall123/callback/companyPhone!notice.act"
	get := func(id, answer string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path+"?csid="+id+"&answer="+answer, nil))
		require.Equal(t, want, w.Code)
		reason := map[int]string{200: "accepted", 404: "unknown_csid", 409: "conflict", 410: "expired"}[want]
		if reason != "" {
			fields := last(reason)
			require.EqualValues(t, want, fields["status"])
			require.Equal(t, receiptRef(id), fields["csidRef"])
		}
		if want == 200 {
			require.Equal(t, "ok", w.Body.String())
		}
	}
	a, b := calls[0].CSID, calls[1].CSID
	for _, retired := range []string{"/companyPhone!notice.act", "/site-control/alerts/oncall/call123/callback", "/api/site-control/alerts/oncall/call123/callback", path + "/retired", callbackBasePath, callbackBasePath + "/companyPhone!notice.act"} {
		old := httptest.NewRecorder()
		handler.ServeHTTP(old, httptest.NewRequest("GET", retired+"?csid="+a+"&answer=Yes", nil))
		require.Equal(t, 404, old.Code)
		last("wrong_path")
	}
	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest("POST", path+"?csid="+a+"&answer=Yes", nil))
	require.Equal(t, 404, post.Code)
	require.Equal(t, "POST", last("wrong_method")["method"])
	get("123", "Yes", 400)
	last("invalid_csid")
	get("111111111111111", "No", 404)
	get("20261223002111ABCDE", "Yes", 400)
	get("20261223002111ABCDE1", "Yes", 400)
	get("20261223002111abcdef", "Yes", 400)
	get("20261223002111ABCDEF", "Yes", 404)
	get(a, "", 400)
	get(a, "Yes&answer=No", 400)
	get(a, "No&csid="+b, 400)
	get(a, "ok", 400)
	last("invalid_answer")
	get(a, "%ZZ", 400)
	last("malformed_query")
	for _, invalid := range []string{"answer_fail", "answer%20fail", "answer+fail", "Answer_fail", "ANSWER_FAIL", "Answer_Fail+"} {
		get(a, invalid, 400)
		last("invalid_answer")
	}
	pending := loadCallAlert(t, s, row.ID)
	require.Equal(t, "waiting", pending.CallStatus)
	require.Equal(t, "calling", pending.Calls[0].Result)
	require.Empty(t, pending.Calls[0].Answer)
	get(a, "Answer_Fail", 200)
	require.Equal(t, "Answer_Fail", last("accepted")["answer"])
	get(a, "Answer_Fail", 200)
	get(a, "Yes", 409)
	recent := loadCallAlert(t, s, row.ID)
	require.Nil(t, recent.CallDue)
	require.Equal(t, "answer_fail", recent.CallStatus)
	require.Equal(t, "Answer_Fail", recent.Calls[0].Answer)
	require.Empty(t, recent.HandlerName)
	get(b, "Yes", 200)
	require.Equal(t, "Yes", last("accepted")["answer"])
	get(b, "No", 409)
	final := loadCallAlert(t, s, row.ID)
	require.Equal(t, "confirmed", final.CallStatus)
	require.Equal(t, "B", final.HandlerName)
	t.Setenv("GVA_SITE_ALERT_PUBLIC_ORIGIN", "https://api.example.org:8443")
	settings, err := s.onCallSettings(ctx)
	require.NoError(t, err)
	require.NotZero(t, settings.LastCallback[row.TenantID])
	require.Equal(t, "https://api.example.org:8443/oncall123/callback/companyPhone!notice.act", settings.CallbackURL)
	require.NoError(t, s.DB.Model(&callReceipt{}).Where("csid = ?", b).Update("deadline_ns", now.UnixNano()).Error)
	get(b, "Yes", 410)
	require.Equal(t, 0, logs.FilterMessage("call123.timeout").Len())
	require.Equal(t, "B", loadCallAlert(t, s, row.ID).HandlerName)
}

func TestCall123FirstConfirmationAndManualOverride(t *testing.T) {
	s, base := afterService(t)
	ctx := t.Context()
	for _, manual := range []bool{true, false} {
		row := levelAlarm(t, s, base, levelContacts())
		now := *row.CallDue
		batch, err := s.claimCalls(ctx, row.ID, now)
		require.NoError(t, err)
		if manual {
			require.NoError(t, s.handleAlert(ctx, 1, "custom", alertHandling{ID: row.ID, Handling: "done"}))
		}
		for _, i := range []int{1, 0} {
			require.NoError(t, reply(t, s, batch[i].CSID, "Yes", now.Add(time.Second)))
		}
		end := loadCallAlert(t, s, row.ID)
		if manual {
			require.Equal(t, "custom", end.HandlerName)
			require.Equal(t, "stopped", end.CallStatus)
			require.NotNil(t, end.HandledAt)
		} else {
			require.Equal(t, "B", end.HandlerName)
			require.Nil(t, end.HandledAt)
		}
		require.False(t, end.Calls[0].Assigned)
		require.Equal(t, !manual, end.Calls[1].Assigned)
	}
}

func TestCall123RecoveryClosesOrphanedReceipts(t *testing.T) {
	s, base := afterService(t)
	row := levelAlarm(t, s, base, levelContacts())
	ctx := t.Context()
	now := *row.CallDue
	calls, err := s.claimCalls(ctx, row.ID, now)
	require.NoError(t, err)
	require.Len(t, calls, 2)
	recovery := now.Unix()
	row.RecoveredAt = &recovery
	require.NoError(t, s.saveAlert(ctx, row))
	require.NoError(t, s.expireReceipts(ctx, now.Add(5*time.Minute)))
	final := loadCallAlert(t, s, row.ID)
	require.Equal(t, "stopped", final.CallStatus)
	require.Nil(t, final.CallDue)
	for _, c := range final.Calls {
		require.Equal(t, "time_out", c.Result)
	}
}

func TestCall123GatewayAddresses(t *testing.T) {
	s, base := afterService(t)
	p, err := findPolicy(s.DB, base.TenantID)
	require.NoError(t, err)
	p.Gateway.Endpoint = "https://voice.example.org/call"
	// The retired callbackUrl field can contain a legacy key. Only callback is supported.
	require.NoError(t, json.Unmarshal([]byte(`{"callbackUrl":"https://old.example.org/api/site-control/alerts/oncall/call123/callback/retired"}`), p.Gateway))
	data, err := json.Marshal(p.Gateway)
	require.NoError(t, err)
	require.NotContains(t, string(data), "callbackUrl")
	require.ErrorIs(t, s.saveOnCall(t.Context(), 1, p), ErrInvalid)
	p.GatewayPassword = "dummy"
	require.NoError(t, s.saveOnCall(t.Context(), 1, p))
	q, err := findPolicy(s.DB, base.TenantID)
	require.NoError(t, err)
	require.Equal(t, p.Gateway, q.Gateway)
	for _, u := range []string{"http://other.example", "https://[::1]", "https://169.254.169.254", "https://10.0.0.1", "https://user@host.test", "https://host.test/?dst=a"} {
		q.Gateway.Endpoint = u
		require.False(t, s.validGateway(*q.Gateway))
	}
	require.ErrorIs(t, checkPublicIP("tcp", "127.0.0.1:443", nil), ErrDenied)

}

func TestCall123ConcurrentTimeoutAndReplies(t *testing.T) {
	s, base := afterService(t)
	ctx := t.Context()

	for _, answer := range []string{"Yes", "No"} {
		row := levelAlarm(t, s, base, levelContacts())
		now := *row.CallDue
		batch, err := s.claimCalls(ctx, row.ID, now)
		require.NoError(t, err)
		start := make(chan struct{})
		results := make(chan error, 4)
		for _, c := range batch {
			for range 2 {
				go func() {
					<-start
					results <- s.finishReceipt(ctx, c.CSID, answer, now.Add(time.Second))
				}()
			}
		}
		close(start)
		for range 4 {
			require.NoError(t, <-results)
		}
		end := loadCallAlert(t, s, row.ID)
		if answer == "Yes" {
			require.Equal(t, "confirmed", end.CallStatus)
			require.NotEqual(t, end.Calls[0].Assigned, end.Calls[1].Assigned)
		} else {
			require.Equal(t, "pending", end.CallStatus)
			claimed := make(chan []callRequest, 2)
			for range 2 {
				go func() {
					calls, e := s.claimCalls(ctx, row.ID, now.Add(2*time.Second))
					results <- e
					claimed <- calls
				}()
			}
			for range 2 {
				require.NoError(t, <-results)
			}
			require.Len(t, append(<-claimed, (<-claimed)...), 2)
			deadline := now.Add(2*time.Second + call123Timeout)
			late := loadCallAlert(t, s, row.ID).Calls[2].CSID
			go func() { results <- s.expireReceipts(ctx, deadline) }()
			require.ErrorIs(t, s.finishReceipt(ctx, late, "Yes", deadline), errReceiptExpired)
			require.NoError(t, <-results)
			end = loadCallAlert(t, s, row.ID)
			require.Equal(t, "pending", end.CallStatus)
			require.Empty(t, end.HandlerName)
			require.Equal(t, "time_out", end.Calls[2].Result)
			require.Equal(t, "time_out", end.Calls[3].Result)
		}
	}
}

func TestCall123UpgradeRetiresRouteSecret(t *testing.T) {
	s := openService(t)
	const legacy = "site_control_call123_routes"
	require.False(t, s.DB.Migrator().HasTable(legacy))
	require.NoError(t, s.DB.Exec("CREATE TABLE site_control_call123_routes (id INTEGER PRIMARY KEY, secret TEXT)").Error)
	require.NoError(t, s.DB.Exec("INSERT INTO site_control_call123_routes VALUES (1, 'retired')").Error)
	for range 2 {
		require.NoError(t, s.Migrate())
		var count int64
		require.NoError(t, s.DB.Table(legacy).Count(&count).Error)
		require.Zero(t, count)
	}
}

func TestCall123CallbackLogRedaction(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	t.Cleanup(zap.ReplaceGlobals(zap.New(core)))
	engine := gin.New()
	API{}.registerCall123Callback(engine)
	handler := WithCall123CallbackLog(engine)
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/health", nil))
	require.Zero(t, logs.Len())
	r := httptest.NewRequest("GET", callbackPath+"/legacy-secret?csid=123456789012345&answer=bad-secret&passid=password-secret", nil)
	r.Header.Set("CF-Connecting-IP", "192.0.2.25")
	r.Header.Set("Authorization", "Bearer auth-secret")
	handler.ServeHTTP(httptest.NewRecorder(), r)
	require.Equal(t, 1, logs.Len())
	fields := logs.All()[0].ContextMap()
	require.Equal(t, "192.0.2.25", fields["reportedIP"])
	require.Equal(t, callbackPath+"/[redacted]", fields["path"])
	require.Len(t, fields["csidRef"], 16)
	data, err := json.Marshal(fields)
	require.NoError(t, err)
	require.NotContains(t, string(data), "secret")
	require.NotContains(t, string(data), "123456789012345")
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", callbackPath+"/", nil))
	require.Equal(t, "redirect", logs.All()[1].ContextMap()["reason"])
}

func TestCall123ReceiptIDCollision(t *testing.T) {
	s, _ := afterService(t)
	at := time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)
	first := callReceipt{CallID: "first"}
	require.NoError(t, first.reserveWithRandom(s.DB, at, bytes.NewReader(make([]byte, 6))))
	require.Equal(t, "20270101000000AAAAAA", first.CSID)
	second := callReceipt{CallID: "second"}
	stream := append(make([]byte, 6), 0, 1, 2, 3, 4, 25)
	require.NoError(t, second.reserveWithRandom(s.DB, at, bytes.NewReader(stream)))
	require.Equal(t, "20270101000000ABCDEZ", second.CSID)
	require.Equal(t, at.Add(5*time.Minute).UnixNano(), second.DeadlineNS)
	third := callReceipt{CallID: "third"}
	collisions := bytes.NewReader(make([]byte, 42))
	require.ErrorContains(t, third.reserveWithRandom(s.DB, at, collisions), "after 6 attempts")
	require.Equal(t, 6, collisions.Len())
	require.Empty(t, third.CSID)
	var saved []callReceipt
	require.NoError(t, s.DB.Order("csid").Find(&saved).Error)
	require.Equal(t, []callReceipt{first, second}, saved)
}

func TestCall123LegacyReceiptDuringUpgrade(t *testing.T) {
	s, _ := afterService(t)
	at := time.Now().UTC().Add(-time.Second)
	old := callReceipt{CSID: "123456789012345", CallID: "old", CreatedNS: at.UnixNano(), DeadlineNS: at.Add(call123Timeout).UnixNano(), Status: "calling"}
	require.NoError(t, s.DB.Create(&old).Error)
	require.NoError(t, s.DB.Create(&testDial{CSID: old.CSID, ID: old.CallID, Result: "calling"}).Error)
	require.NoError(t, s.Migrate())
	engine := gin.New()
	API{service: s}.registerCall123Callback(engine)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest("GET", callbackPath+"?csid="+old.CSID+"&answer=Yes", nil))
	require.Equal(t, 200, w.Code)
	var dial testDial
	require.NoError(t, s.DB.First(&dial, "id = ?", old.CallID).Error)
	require.Equal(t, old.CSID, dial.CSID)
	require.Equal(t, "Yes", dial.Result)
}
