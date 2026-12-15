package sitechannel

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
	"github.com/stretchr/testify/require"
)

func TestManagedPeerFallsBackOnlyForAnAuthorizedChannelRoute(t *testing.T) {
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/site/v17/machine/mobile/alerts" || r.Header.Get("X-V17-Signature") == "" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer service.Close()
	u, err := url.Parse(service.URL)
	require.NoError(t, err)
	site := sitecontrol.Site{ID: "one", TenantID: "t"}
	person := sitecontrol.Person{ID: "employee", Issuer: "https://auth.example.test", Subject: "alice"}
	grant := sitecontrol.Grant{ID: "grant", SiteID: "one", TenantID: "t", PersonID: "employee", Version: 2, Channel: sitecontrol.Mobile}
	var output struct{ OK bool }
	calls := 0
	c := Client{resolve: func(s sitecontrol.Site, channel string) (sitecontrol.ChannelPeer, bool) {
		calls++
		return sitecontrol.ChannelPeer{Origin: *u, Client: service.Client(), Key: bytes.Repeat([]byte{2}, 32)}, channel == sitecontrol.Mobile && s.ID == "one"
	}}
	require.Error(t, c.Call(t.Context(), site, grant, person, "GET", "/api/n9e/self/profile", nil, nil, &output))
	require.Zero(t, calls)
	require.NoError(t, c.Call(t.Context(), site, grant, person, "GET", "/site/v17/machine/mobile/alerts", nil, nil, &output))
	require.True(t, output.OK)
	require.Equal(t, 1, calls)
	grant.Channel = sitecontrol.Notify
	require.Error(t, c.Call(t.Context(), site, grant, person, "POST", "/site/v17/machine/notify/eligibility", nil, nil, &output))
	require.Equal(t, 2, calls)
}
