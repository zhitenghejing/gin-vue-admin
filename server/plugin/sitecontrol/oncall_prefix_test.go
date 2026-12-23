package sitecontrol

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestShanghaiDialRules(t *testing.T) {
	s := openService(t)
	for _, tc := range []struct{ phone, mode, want, area string }{
		{"13801600000", "", "13801600000", "上海"},
		{"013801600000", "auto", "13801600000", "上海"},
		{"+8613801600000", "zero", "013801600000", "上海"},
		{"13800000000", "auto", "013800000000", "北京"},
		{"013800000000", "auto", "013800000000", "北京"},
		{"8613800000000", "direct", "13800000000", "北京"},
		{"19999990000", "auto", "19999990000", ""},
		{"19999990000", "zero", "019999990000", ""},
		{"02112345678", "auto", "02112345678", ""},
		{"+14155551212", "auto", "+14155551212", ""},
	} {
		plan, err := resolveDial(s.DB, tc.phone, tc.mode)
		require.NoError(t, err)
		require.Equal(t, tc.want, plan.Destination, tc.phone)
		require.Equal(t, tc.area, plan.Area)
	}
	_, err := resolveDial(s.DB, "13800000000", "bad")
	require.ErrorIs(t, err, ErrInvalid)
	a := afterPolicy()
	a.Contacts[1].Level = 1
	a.Contacts[1].Phone = "0" + a.Contacts[0].Phone
	require.ErrorIs(t, a.validate(), ErrInvalid)
}

func TestPhoneCorrectionSurvivesLibraryUpdate(t *testing.T) {
	s := openService(t)
	ctx := t.Context()
	require.ErrorIs(t, s.correctPhone(ctx, 1, phoneCorrection{"1380", "上海"}), ErrInvalid)
	require.NoError(t, s.correctPhone(ctx, 1, phoneCorrection{"1380000", "上海"}))
	plan, err := resolveDial(s.DB, "13800000000", "auto")
	require.NoError(t, err)
	require.True(t, plan.Corrected)
	require.False(t, plan.Prefixed)
	plan, err = resolveDial(s.DB, "13800000000", "zero")
	require.NoError(t, err)
	require.True(t, plan.Prefixed)
	r, err := gzip.NewReader(bytes.NewReader(bundledPhoneData))
	require.NoError(t, err)
	defer r.Close()
	data, err := io.ReadAll(r)
	require.NoError(t, err)
	require.Equal(t, "2502", string(data[:4]))
	changed, err := s.installPhoneData(ctx, 1, data)
	require.NoError(t, err)
	require.False(t, changed)
	copy(data[:4], "2503")
	changed, err = s.installPhoneData(ctx, 1, data)
	require.NoError(t, err)
	require.True(t, changed)
	_, err = s.installPhoneData(ctx, 1, data[:400])
	require.ErrorIs(t, err, ErrInvalid)
	plan, err = resolveDial(s.DB, "13800000000", "auto")
	require.NoError(t, err)
	require.Equal(t, "202503", plan.Version)
	require.NotNil(t, plan.UpdatedAt)
	require.True(t, plan.Corrected)
	require.False(t, plan.Prefixed)
	require.NoError(t, s.correctPhone(ctx, 1, phoneCorrection{"1380000", ""}))
	plan, err = resolveDial(s.DB, "13800000000", "auto")
	require.NoError(t, err)
	require.False(t, plan.Corrected)
	require.True(t, plan.Prefixed)
}

func TestLocalDialMatchesTestAndAlarmHistory(t *testing.T) {
	dst := make(chan string, 4)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dst <- readCall123POST(t, r, "https://dev4.example.test/oncall123/callback/companyPhone!notice.act")["dst"]
	}))
	defer server.Close()
	s, row := afterServiceAt(t, &callGateway{Provider: call123, Endpoint: server.URL, client: server.Client()})
	ctx := t.Context()
	row = levelAlarm(t, s, row, []onCallContact{
		{Level: 1, Name: "A", Phone: "13801600000", DialMode: "zero"},
		{Level: 1, Name: "B", Phone: "13800000000", DialMode: "direct"},
	})
	require.NoError(t, s.DB.Model(&row).Update("call_due", time.Now().UTC().Add(-time.Second)).Error)
	require.NoError(t, s.dispatchCall(ctx, row.ID))
	require.Len(t, dst, 2)
	require.ElementsMatch(t, []string{"013801600000", "13800000000"}, []string{<-dst, <-dst})
	stored := loadCallAlert(t, s, row.ID)
	require.Empty(t, stored.Calls[0].DialedPhone)
	require.True(t, stored.Calls[0].Prefixed)
	require.NoError(t, reply(t, s, stored.Calls[0].CSID, "Yes", time.Now()))
	page, err := s.alerts(ctx, alertQuery{Page: 1, PageSize: 10})
	require.NoError(t, err)
	var found bool
	for _, item := range page.List {
		if item.ID == row.ID {
			found = true
			require.Equal(t, "013801600000", item.Calls[0].DialedPhone)
			require.Equal(t, "上海", item.Calls[0].DialArea)
			require.Equal(t, "13800000000", item.Calls[1].DialedPhone)
		}
	}
	require.True(t, found)
	p, err := findPolicy(s.DB, row.TenantID)
	require.NoError(t, err)
	in := testDialInput{policyRef: policyRef{p.TenantID, p.Version}, Gateway: p.Gateway, RequestID: uuid.NewString(), ConfirmRealCall: true, Phone: "13801600000", DialMode: "zero", ExpectedDestination: "13801600000"}
	_, err = s.dialTest(ctx, 1, in)
	require.ErrorIs(t, err, ErrConflict)
	in.ExpectedDestination = "013801600000"
	item, err := s.dialTest(ctx, 1, in)
	require.NoError(t, err)
	require.True(t, item.Prefixed)
	require.Eventually(t, func() bool {
		rows, err := s.testDials(ctx, p.TenantID)
		return err == nil && len(rows) == 1 && rows[0].Submit == "HTTP 200"
	}, 3*time.Second, 10*time.Millisecond)
	require.Len(t, dst, 1)
	require.Equal(t, in.ExpectedDestination, <-dst)
}
