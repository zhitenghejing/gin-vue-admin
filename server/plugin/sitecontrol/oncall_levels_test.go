package sitecontrol

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func levelContacts() []onCallContact {
	return []onCallContact{
		{Level: 1, Name: "A", Phone: "00000000001"},
		{Level: 1, Name: "B", Phone: "00000000002"},
		{Level: 2, Name: "A", Phone: "00000000001"},
		{Level: 2, Name: "C", Phone: "00000000003"},
		{Level: 3, Name: "D", Phone: "00000000004"},
		{Level: 4, Name: "B", Phone: "00000000002"},
	}
}

func levelAlarm(t *testing.T, s Service, row alertMessage, contacts []onCallContact) alertMessage {
	t.Helper()
	p, err := findPolicy(s.DB, row.TenantID)
	require.NoError(t, err)
	p.AfterHours.Contacts = contacts
	require.NoError(t, s.saveOnCall(t.Context(), 1, p))
	row.ID = uuid.NewString()
	row.EventKey = uuid.NewString()
	row.CallDue = nil
	require.NoError(t, s.saveAlert(t.Context(), row))
	return loadCallAlert(t, s, row.ID)
}

func TestOnCallLevelValidation(t *testing.T) {
	p := afterPolicy()
	p.Contacts = nil
	require.NoError(t, p.validateContacts(false))
	require.ErrorIs(t, p.validate(), ErrInvalid)
	p.Contacts = []onCallContact{{Name: "one", Phone: "00000000100"}, {}, {}}
	require.NoError(t, p.validate())
	require.Len(t, p.Contacts, 1)
	require.Equal(t, 1, p.Contacts[0].Level)
	p.Contacts = levelContacts()
	require.NoError(t, p.validate())
	p.Contacts[0].Level = 5
	require.ErrorIs(t, p.validate(), ErrInvalid)
	p.Contacts = levelContacts()
	p.Contacts[1].Phone = p.Contacts[0].Phone
	require.ErrorIs(t, p.validate(), ErrInvalid)
}

func TestOnCallPeersStartTogetherAndConfirmBeforeOtherReturns(t *testing.T) {
	arrived := make(chan string, 8)
	release := make(chan struct{})
	second := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		phone := readCall123POST(t, r, "https://dev4.example.test/oncall123/callback/companyPhone!notice.act")["dst"]
		arrived <- phone
		if phone == "00000000002" {
			<-second
			fmt.Fprint(w, "ok")
			return
		}
		<-release
		fmt.Fprint(w, "fail")
	}))
	defer server.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
		select {
		case <-second:
		default:
			close(second)
		}
	}()
	s, row := afterServiceAt(t, &callGateway{Provider: call123, Endpoint: server.URL, client: server.Client()})
	row = levelAlarm(t, s, row, levelContacts())
	ctx := t.Context()
	require.NoError(t, s.DB.Model(&row).Update("call_due", time.Now().UTC().Add(-time.Second)).Error)
	done := make(chan error, 1)
	go func() { done <- s.dispatchCall(ctx, row.ID) }()
	var phones []string
	for range 2 {
		select {
		case phone := <-arrived:
			phones = append(phones, phone)
		case <-time.After(4 * time.Second):
			t.Fatal("a peer was blocked by an outstanding call")
		}
	}
	require.ElementsMatch(t, []string{"00000000001", "00000000002"}, phones)
	require.NoError(t, s.dispatchCall(ctx, row.ID))
	pending := loadCallAlert(t, s, row.ID)
	require.NoError(t, reply(t, s, pending.Calls[1].CSID, "Yes", time.Now()))
	close(second)
	require.Eventually(t, func() bool {
		var current alertMessage
		return s.DB.First(&current, "id = ?", row.ID).Error == nil && current.CallStatus == "confirmed" && current.CallDue == nil
	}, 4*time.Second, 10*time.Millisecond)
	require.NoError(t, reply(t, s, pending.Calls[0].CSID, "No", time.Now()))
	close(release)
	require.NoError(t, <-done)
	require.NoError(t, s.dispatchCall(ctx, row.ID))
	require.Empty(t, arrived)
	final := loadCallAlert(t, s, row.ID)
	require.Equal(t, "confirmed", final.CallStatus)
	require.Len(t, final.Calls, 2)
	require.Equal(t, "unconfirmed", final.Calls[0].Result)
	require.Equal(t, "confirmed", final.Calls[1].Result)
	require.Equal(t, final.Calls[0].StartedAt, final.Calls[1].StartedAt)
}

func TestOnCallAllLevelsAndMixedReplies(t *testing.T) {
	s, base := afterService(t)
	ctx := t.Context()
	for _, tc := range []struct {
		results []string
		state   string
	}{
		{[]string{"No", "No", "No", "No", "No", "No"}, "exhausted"},
		{[]string{"No", "No", "No", "Yes"}, "confirmed"},
		{[]string{"Answer_Fail", "No"}, "answer_fail"},
		{[]string{"No", "No", "No", "No", "No", "Yes"}, "confirmed"},
	} {
		row := levelAlarm(t, s, base, levelContacts())
		now := *row.CallDue
		n := 0
		for level, size := range []int{2, 2, 1, 1} {
			batch, err := s.claimCalls(ctx, row.ID, now)
			require.NoError(t, err)
			require.Len(t, batch, size)
			for i, call := range batch {
				require.Equal(t, level+1, call.Level)
				require.NoError(t, reply(t, s, call.CSID, tc.results[n], now))
				n++
				if i+1 < size {
					concurrent, err := s.claimCalls(ctx, row.ID, now)
					require.NoError(t, err)
					require.Empty(t, concurrent)
				}
			}
			if n == len(tc.results) {
				break
			}
		}
		final := loadCallAlert(t, s, row.ID)
		require.Equal(t, tc.state, final.CallStatus)
		require.Nil(t, final.CallDue)
		require.Len(t, final.Calls, len(tc.results))
	}
	row := levelAlarm(t, s, base, levelContacts()[:1])
	batch, err := s.claimCalls(ctx, row.ID, *row.CallDue)
	require.NoError(t, err)
	require.Len(t, batch, 1)
	require.NoError(t, reply(t, s, batch[0].CSID, "No", *row.CallDue))
	require.Equal(t, "exhausted", loadCallAlert(t, s, row.ID).CallStatus)
}

func TestOnCallLevelRehearsal(t *testing.T) {
	p := afterPolicy()
	p.Contacts = levelContacts()
	for _, tc := range []struct {
		scenario string
		count    int
		status   string
	}{
		{"first", 2, "confirmed"}, {"person", 4, "confirmed"}, {"fourth", 6, "confirmed"}, {"early", 0, "stopped"}, {"mid", 4, "stopped"}, {"exhausted", 6, "exhausted"},
	} {
		row, err := (onCallRehearsal{Policy: *p, At: "2026-12-19 20:00", Severity: 1, Scenario: tc.scenario, ConfirmAt: 4}).run()
		require.NoError(t, err)
		require.Equal(t, tc.status, row.CallStatus)
		require.Len(t, row.Calls, tc.count)
		if tc.count >= 2 {
			require.Equal(t, 1, row.Calls[1].Level)
			require.Equal(t, row.Calls[0].StartedAt, row.Calls[1].StartedAt)
		}
	}
}
