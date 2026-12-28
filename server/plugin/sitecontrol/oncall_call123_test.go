package sitecontrol

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func afterPolicy() *afterHoursPolicy {
	return &afterHoursPolicy{Days: []int{1, 2, 3, 4, 5}, Start: "09:00", End: "18:00", Exceptions: map[string]string{"2026-10-01": "holiday", "2026-10-10": "work"},
		Contacts: []onCallContact{{Name: "主班", Phone: "13800000001"}, {Name: "二线", Phone: "+8613800000002"}, {Name: "三线", Phone: "13800000003"}}}
}

func TestAfterHoursCalendar(t *testing.T) {
	a := afterPolicy()
	require.NoError(t, a.validate())
	require.Equal(t, 5, a.DelayMinutes)
	for at, eligible := range map[string]bool{
		"2026-10-01 11:30": true, "2026-10-10 11:30": false, "2026-10-10 18:00": true,
		"2026-12-18 08:59": true, "2026-12-18 09:00": false, "2026-12-18 17:59": false, "2026-12-18 18:00": true,
		"2026-12-19 10:00": true, "2026-12-20 11:30": true,
	} {
		now, err := time.ParseInLocation("2006-01-02 15:04", at, beijing)
		require.NoError(t, err)
		_, match := a.period(now.UTC())
		require.Equal(t, eligible, match, at)
	}
	a.Contacts[0].Phone = "13800000002"
	require.NoError(t, a.validate())
	a.Contacts[1].Level = 1
	require.ErrorIs(t, a.validate(), ErrInvalid)
	a = afterPolicy()
	a.Exceptions["2026-02-29"] = "work"
	require.ErrorIs(t, a.validate(), ErrInvalid)
	a = afterPolicy()
	a.DelayMinutes = 121
	require.ErrorIs(t, a.validate(), ErrInvalid)
	a = afterPolicy()
	a.Contacts = a.Contacts[:2]
	require.NoError(t, a.validate())
}

func afterService(t *testing.T) (Service, alertMessage) {
	t.Helper()
	return afterServiceAt(t, &callGateway{Provider: call123, Endpoint: call123HTTP})
}

func afterServiceAt(t *testing.T, gateway *callGateway) (Service, alertMessage) {
	t.Helper()
	t.Setenv("GVA_SITE_ALERT_PUBLIC_ORIGIN", "https://dev4.example.test")
	f := automaticAPI(t)
	s := f.api.service
	s.onCall = gateway
	row, err := (nightingaleAlert{ID: 1, RuleName: "磁盘故障", TriggerTime: time.Now().Unix(), Severity: 1}).message(uuid.NewString(), f.tenant)
	require.NoError(t, err)
	p := onCallPolicy{TenantID: f.tenant.ID, Enabled: true, Gateway: &customerGateway{Endpoint: gateway.Endpoint, EntID: "org", CallerID: "caller"}, GatewayPassword: "p+&?#"}
	a := afterPolicy()
	a.Days = []int{}
	a.Exceptions = nil
	p.AfterHours = a
	require.NoError(t, s.saveOnCall(t.Context(), 1, p))
	require.NoError(t, s.saveAlert(t.Context(), row))
	out := loadCallAlert(t, s, row.ID)
	require.Equal(t, "delayed", out.CallStatus)
	require.Equal(t, 5*time.Minute, out.CallDue.Sub(*out.CallReceivedAt))
	return s, out
}

func readCall123POST(t *testing.T, r *http.Request, callback string) map[string]string {
	t.Helper()
	var body map[string]string
	if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.Header.Get("Content-Type") != "application/json" {
		t.Error("expected a JSON POST without query parameters")
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) != 7 {
		t.Error("invalid Call123 JSON body")
	}
	for _, key := range []string{"entid", "passid", "callid", "dst", "ttscontent", "csid", "callback"} {
		if body[key] == "" {
			t.Errorf("missing Call123 field %s", key)
		}
	}
	if valid, _ := regexp.MatchString(`^[0-9]{14}[A-Z]{6}$`, body["csid"]); !valid || body["callback"] != callback {
		t.Error("unexpected receipt address or ID")
	}
	return body
}

func TestCall123RequiresValidCallbackOrigin(t *testing.T) {
	t.Setenv("GVA_SITE_ALERT_PUBLIC_ORIGIN", "http://bad.example.org")
	_, err := (Service{}).customerCall123(customerGateway{Endpoint: call123HTTP, EntID: "org", CallerID: "caller"}, "secret")
	require.ErrorIs(t, err, ErrUnavailable)
}

func TestCall123FiveTriesAreOneRound(t *testing.T) {
	t.Setenv("GVA_PREVIEW_BUILD_ID", "dev4")
	for _, tc := range []struct {
		name    string
		answers []string
		final   string
	}{
		{"second", []string{"fail", " ok\n"}, "confirmed"},
		{"third", []string{"fail", "fail", "ok"}, "confirmed"},
		{"none", []string{"fail", "fail", "fail"}, "exhausted"},
		{"invalid", []string{"not ok"}, "unknown"},
		{"http", []string{"error"}, "unknown"},
		{"redirect", []string{"redirect"}, "unknown"},
		{"limit", []string{"ok" + fmt.Sprintf("%200s", "")}, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			receive := make(chan string, 8)
			ids := make(chan map[string]string, 8)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := readCall123POST(t, r, "https://dev4.example.test/oncall123/callback/companyPhone!notice.act")
				if r.URL.Path != "/callmanager/v2/call/internal" || q["entid"] != "org" || q["passid"] != "p+&?#" || q["callid"] != "caller" || q["ttscontent"] != "warn" {
					t.Error("wrong gateway request")
				}
				i := len(receive)
				receive <- q["dst"]
				ids <- q
				if i >= len(tc.answers) {
					t.Error("unexpected retry")
					return
				}
				switch tc.answers[i] {
				case "error":
					w.WriteHeader(500)
					fmt.Fprint(w, "fail")
				case "redirect":
					http.Redirect(w, r, "/other", 302)
				default:
					fmt.Fprint(w, tc.answers[i])
				}
			}))
			defer server.Close()
			cfg := callGateway{Provider: call123, Endpoint: server.URL + "/callmanager/call!internal", EntID: "org", PassID: "p+&?#", CallerID: "caller"}
			data, err := json.Marshal(cfg)
			require.NoError(t, err)
			path := filepath.Join(t.TempDir(), "provider.json")
			require.NoError(t, os.WriteFile(path, data, 0600))
			transport, err := loadCallGateway(path)
			require.NoError(t, err)
			require.Empty(t, transport.PassID)
			require.Empty(t, transport.EntID)
			transport.client.Transport = server.Client().Transport
			s, row := afterServiceAt(t, transport)
			engine := gin.New()
			API{service: s}.registerCall123Callback(engine)
			require.NoError(t, s.dispatchCall(ctx, row.ID))
			require.Empty(t, receive)
			require.NoError(t, s.DB.Model(&row).Update("call_due", time.Now().UTC().Add(-time.Second)).Error)
			for i, body := range tc.answers {
				require.NoError(t, s.dispatchCall(ctx, row.ID))
				require.NoError(t, s.dispatchCall(ctx, row.ID))
				pending := loadCallAlert(t, s, row.ID)
				require.Equal(t, "waiting", pending.CallStatus)
				require.Len(t, pending.Calls, i+1)
				c := pending.Calls[i]
				require.Equal(t, "calling", c.Result)
				require.NotEmpty(t, c.Submit)
				if tc.final == "unknown" {
					require.NoError(t, s.expireReceipts(ctx, *c.Deadline))
					require.Equal(t, "time_out", loadCallAlert(t, s, row.ID).Calls[i].Result)
					require.Len(t, receive, 1)
					return
				}
				answer := "No"
				if body != "fail" {
					answer = "Yes"
				}
				require.Len(t, ids, 1)
				post := <-ids
				id := post["csid"]
				require.Equal(t, c.CSID, id)
				res := httptest.NewRecorder()
				engine.ServeHTTP(res, httptest.NewRequest("GET", post["callback"]+"?csid="+id+"&answer="+answer, nil))
				require.Equal(t, http.StatusOK, res.Code)
				require.Equal(t, "ok", res.Body.String())
			}
			end := loadCallAlert(t, s, row.ID)
			require.Equal(t, tc.final, end.CallStatus)
			require.Nil(t, end.CallDue)
			require.Nil(t, end.RecoveredAt)
			require.Len(t, end.Calls, len(tc.answers))
			require.Len(t, receive, len(tc.answers))
			raw, _ := json.Marshal(end)
			for i := range tc.answers {
				phone := afterPolicy().Contacts[i].Phone
				require.Equal(t, fmt.Sprintf("01380000000%d", i+1), <-receive)
				require.NotContains(t, string(raw), phone)
				require.NotEmpty(t, end.Calls[i].CallID)
			}
		})
	}
}

func TestCall123RecoveryAndRestart(t *testing.T) {
	for _, action := range []string{"early", "mid", "restart", "handled", "duplicate", "warning", "gateway-change"} {
		t.Run(action, func(t *testing.T) {
			s, row := afterService(t)
			ctx := context.Background()
			next := row
			next.ID = uuid.NewString()
			if action == "warning" {
				next.EventKey = "other"
				next.Severity = 2
				next.CallDue = nil
				require.NoError(t, s.saveAlert(ctx, next))
				require.Equal(t, "not_critical", loadCallAlert(t, s, next.ID).CallStatus)
				return
			}
			if action == "duplicate" {
				require.NoError(t, s.saveAlert(ctx, next))
				require.Equal(t, *row.CallDue, *loadCallAlert(t, s, row.ID).CallDue)
				return
			}
			now := *row.CallDue
			recovery := now.Unix()
			next.RecoveredAt = &recovery
			if action == "early" {
				require.NoError(t, s.saveAlert(ctx, next))
			}
			if action == "gateway-change" {
				require.NoError(t, s.DB.Model(&row).Update("call_mode", callPreview).Error)
			}
			c, err := s.claimCall(ctx, row.ID, now)
			require.NoError(t, err)
			if action == "early" || action == "gateway-change" {
				require.Empty(t, c.CallID)
				require.Equal(t, "stopped", loadCallAlert(t, s, row.ID).CallStatus)
				return
			}
			require.NotEmpty(t, c.CallID)
			if action == "restart" {
				require.NoError(t, s.expireReceipts(ctx, now.Add(call123Timeout)))
				require.Equal(t, "time_out", loadCallAlert(t, s, row.ID).Calls[0].Result)
				c2, err := s.claimCall(ctx, row.ID, now.Add(time.Hour))
				require.NoError(t, err)
				require.NotEmpty(t, c2.CallID)
				require.Equal(t, 2, c2.Level)
				require.NotEqual(t, c.CSID, c2.CSID)
				return
			}
			if action == "mid" {
				require.NoError(t, s.saveAlert(ctx, next))
			} else {
				require.NoError(t, s.handleAlert(ctx, 1, "管理员", alertHandling{ID: row.ID, Handling: "人工处理"}))
			}
			require.NoError(t, reply(t, s, c.CSID, "No", now.Add(time.Second)))
			end := loadCallAlert(t, s, row.ID)
			require.Equal(t, "stopped", end.CallStatus)
			require.Nil(t, end.CallDue)
			require.Equal(t, "unconfirmed", end.Calls[0].Result)
		})
	}
}

func TestCall123OnlyRehearsalSimulates(t *testing.T) {
	t.Setenv("GVA_PREVIEW_BUILD_ID", "demo")
	path := filepath.Join(t.TempDir(), "provider.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"provider":"call123-preview"}`), 0600))
	_, err := loadCallGateway(path)
	require.ErrorIs(t, err, ErrInvalid)
	live := callGateway{Provider: call123, Endpoint: "http://other.example", EntID: "a", PassID: "b", CallerID: "c", AllowHTTP: true}
	require.ErrorIs(t, live.initLiveClient(), ErrInvalid)
	live.Endpoint = "https://example.com"
	require.NoError(t, live.initLiveClient())
	for name, status := range map[string]string{"early": "stopped", "mid": "stopped", "first": "confirmed", "second": "confirmed", "third": "confirmed", "unknown": "unknown", "exhausted": "exhausted"} {
		row, err := (onCallRehearsal{Policy: *afterPolicy(), At: "2026-12-19 11:30", Severity: 1, Scenario: name}).run()
		require.NoError(t, err)
		require.Equal(t, status, row.CallStatus)
		require.Nil(t, row.CallDue)
	}
}

func TestRecoveryDelayPeriods(t *testing.T) {
	a := afterPolicy()
	a.DelayMinutes, a.DelaySeconds = 7, 15
	a.DelayPeriods = []delayPeriod{
		{Start: "22:00", End: "05:59", DelaySeconds: 1},
		{Start: "06:00", End: "06:00", DelayMinutes: 1, DelaySeconds: 59},
		{Start: "18:00", End: "19:59", DelayMinutes: 2, DelaySeconds: 30},
	}
	require.NoError(t, a.validate())
	for clock, seconds := range map[string]int{
		"00:00:00": 1, "05:59:59": 1, "06:00:59": 119, "06:01:00": 435, "17:59:59": 435,
		"18:00:00": 150, "19:59:59": 150, "20:00:00": 435, "21:59:59": 435, "22:00:00": 1, "23:59:59": 1,
	} {
		now, err := time.ParseInLocation(time.DateTime, "2026-12-19 "+clock, beijing)
		require.NoError(t, err)
		row := alertMessage{Severity: 1}
		row.planAfterHours(onCallPolicy{AfterHours: a}, now.UTC())
		require.Equal(t, "delayed", row.CallStatus, clock)
		require.Equal(t, seconds, row.CallDelayMinutes*60+row.CallDelaySeconds, clock)
		require.Equal(t, time.Duration(seconds)*time.Second, row.CallDue.Sub(now), clock)
	}
	r := onCallRehearsal{Policy: *a, At: "2026-12-19 23:59", Severity: 1, Scenario: "first"}
	out, err := r.run()
	require.NoError(t, err)
	require.Len(t, out.Calls, 1)
	require.Equal(t, time.Second, out.Calls[0].StartedAt.Sub(*out.CallReceivedAt))
	r.Scenario = "early"
	out, err = r.run()
	require.NoError(t, err)
	require.GreaterOrEqual(t, *out.RecoveredAt, out.CallReceivedAt.Unix())
	require.Empty(t, out.Calls)
	r.At = "2026-12-18 14:30"
	out, err = r.run()
	require.NoError(t, err)
	require.Equal(t, "work_hours", out.CallStatus)
	require.Nil(t, out.CallDue)
}

func TestRecoveryDelayValidation(t *testing.T) {
	p := afterPolicy()
	p.DelayMinutes = 14
	require.NoError(t, p.validate())
	require.Equal(t, 14, p.DelayMinutes)
	p.DelayMinutes, p.DelaySeconds = 0, 20
	require.NoError(t, p.validate())
	base := delayPeriod{Start: "23:00", End: "01:00", DelayMinutes: 5}
	for _, other := range []delayPeriod{
		{Start: "22:00", End: "23:00", DelayMinutes: 1},
		{Start: "00:00", End: "00:15", DelayMinutes: 1},
		{Start: "23:30", End: "01:15", DelayMinutes: 1},
		{Start: "09:00", End: "24:00", DelayMinutes: 1},
		{Start: "9:00", End: "10:00", DelayMinutes: 1},
		{Start: "09:00", End: "10:00"},
		{Start: "09:00", End: "10:00", DelayMinutes: -1},
		{Start: "09:00", End: "10:00", DelaySeconds: 60},
		{Start: "09:00", End: "10:00", DelayMinutes: 120, DelaySeconds: 1},
	} {
		p.DelayPeriods = []delayPeriod{base, other}
		require.ErrorIs(t, p.validate(), ErrInvalid, other)
	}
	p.DelayPeriods = []delayPeriod{base, {"02:00", "02:59", 120, 0}, {"03:00", "03:59", 0, 1}}
	require.NoError(t, p.validate())
	p.DelayPeriods = append(p.DelayPeriods, delayPeriod{"04:00", "04:59", 5, 0})
	require.ErrorIs(t, p.validate(), ErrInvalid)
	p.DelayPeriods = []delayPeriod{}
	p.DelaySeconds = 0
	require.ErrorIs(t, p.validate(), ErrInvalid)
}

func TestRecoveryDelayQueue(t *testing.T) {
	s, first := afterService(t)
	ctx := t.Context()
	p, err := findPolicy(s.DB, first.TenantID)
	require.NoError(t, err)
	p.AfterHours.IgnoreNational = true
	p.AfterHours.DelayPeriods = []delayPeriod{{Start: "00:00", End: "23:59", DelaySeconds: 17}}
	require.NoError(t, s.saveOnCall(ctx, 1, p))
	for _, recoverEarly := range []bool{true, false} {
		event := alertMessage{ID: uuid.NewString(), SiteID: first.SiteID, TenantID: first.TenantID, EventKey: uuid.NewString(), Severity: 1}
		require.NoError(t, s.saveAlert(ctx, event))
		row := loadCallAlert(t, s, event.ID)
		require.Equal(t, 17, row.CallDelaySeconds)
		require.Equal(t, 17*time.Second, row.CallDue.Sub(*row.CallReceivedAt))
		require.NoError(t, s.saveAlert(ctx, event))
		require.Equal(t, row.CallDue, loadCallAlert(t, s, event.ID).CallDue)
		calls, err := s.claimCalls(ctx, event.ID, row.CallDue.Add(-time.Millisecond))
		require.NoError(t, err)
		require.Empty(t, calls)
		if recoverEarly {
			at := row.CallReceivedAt.Add(8 * time.Second).Unix()
			event.RecoveredAt = &at
			require.NoError(t, s.saveAlert(ctx, event))
		}
		calls, err = s.claimCalls(ctx, event.ID, *row.CallDue)
		require.NoError(t, err)
		if recoverEarly {
			require.Empty(t, calls)
		} else {
			require.Len(t, calls, 1)
		}
	}
}

func TestCall123CustomerCallback(t *testing.T) {
	const custom = "https://alerts.example.org:8443/customer/notify/"
	const temporary = "https://preview.example.org/temporary/"
	const fallback = "https://changed.example.org/oncall123/callback/companyPhone!notice.act"
	sent := make(chan string, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent <- readCall123POST(t, r, custom)["callback"]
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	s, row := afterServiceAt(t, &callGateway{Provider: call123, Endpoint: server.URL, client: server.Client()})
	ctx := t.Context()
	p, err := findPolicy(s.DB, row.TenantID)
	require.NoError(t, err)
	t.Setenv("GVA_SITE_ALERT_PUBLIC_ORIGIN", "http://invalid.example.org")
	for _, invalid := range []string{"not a URL", "http://example.org/", "https://user:pass@example.org/", "https://127.0.0.1/", "https://example.org/?key=x", "https://example.org/#frag"} {
		p.Gateway.Callback = invalid
		require.ErrorIs(t, s.saveOnCall(ctx, 1, p), ErrInvalid)
		_, err = s.testGateway(testDialInput{Gateway: p.Gateway}, p)
		require.ErrorIs(t, err, ErrInvalid)
	}
	require.NoError(t, json.Unmarshal([]byte(`{"callback":"`+custom+`"}`), p.Gateway))
	require.NoError(t, s.saveOnCall(ctx, 1, p))
	saved, err := findPolicy(s.DB, row.TenantID)
	require.NoError(t, err)
	require.Equal(t, custom, saved.Gateway.Callback)
	require.Equal(t, p.SealedPass, saved.SealedPass)
	draft := *saved.Gateway
	draft.Callback = temporary
	g, err := s.testGateway(testDialInput{Gateway: &draft}, saved)
	require.NoError(t, err)
	require.Equal(t, temporary, g.CallbackURL)

	t.Setenv("GVA_SITE_ALERT_PUBLIC_ORIGIN", "https://changed.example.org")
	row = levelAlarm(t, s, row, levelContacts()[:1])
	require.NoError(t, s.DB.Model(&row).Update("call_due", time.Now().UTC().Add(-time.Second)).Error)
	require.NoError(t, s.dispatchCall(ctx, row.ID))
	select {
	case address := <-sent:
		require.Equal(t, custom, address)
	case <-time.After(3 * time.Second):
		t.Fatal("missing automatic POST")
	}
	settings, err := s.onCallSettings(ctx)
	require.NoError(t, err)
	require.Equal(t, fallback, settings.CallbackURL)
	require.Len(t, settings.Policies, 1)
	p = settings.Policies[0]
	require.Equal(t, custom, p.Gateway.Callback)
	p.Gateway.Callback = ""
	require.NoError(t, s.saveOnCall(ctx, 1, p))
	p, err = findPolicy(s.DB, row.TenantID)
	require.NoError(t, err)
	g, err = s.gatewayFor(p)
	require.NoError(t, err)
	require.Equal(t, fallback, g.CallbackURL)
}
