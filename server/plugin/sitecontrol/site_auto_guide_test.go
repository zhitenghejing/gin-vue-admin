package sitecontrol

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAutomaticGuideBoundToItsContentsAndExpiry(t *testing.T) {
	f := automaticAPI(t)
	f.engine.GET("/api/site-control/onboarding-guide", f.api.guide)
	var overview struct {
		Guide string `json:"onboardingGuide"`
	}
	f.call(t, "site-control/overview", nil, &overview)
	require.NotEmpty(t, overview.Guide)
	address, err := url.Parse(overview.Guide)
	require.NoError(t, err)
	require.Equal(t, "/api/site-control/onboarding-guide", address.Path)
	expiry, err := strconv.ParseInt(address.Query().Get("expires"), 10, 64)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(7*24*time.Hour), time.Unix(expiry, 0), 5*time.Second)
	download := func(link string, status int) string {
		rec := httptest.NewRecorder()
		f.engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, link, nil))
		require.Equal(t, status, rec.Code)
		require.Equal(t, "no-store, no-transform", rec.Header().Get("Cache-Control"))
		if status == http.StatusOK {
			require.Contains(t, rec.Header().Get("Content-Disposition"), "attachment")
			require.Equal(t, "application/octet-stream", rec.Header().Get("Content-Type"))
			require.Equal(t, guideHTML, rec.Body.Bytes())
		}
		return rec.Body.String()
	}
	text := download(overview.Guide, http.StatusOK)
	require.Contains(t, text, "保存并连接")
	require.Contains(t, text, "院内 DNS")
	require.NotContains(t, text, f.tenant.ID)
	require.NotContains(t, text, "PRIVATE KEY")
	require.NotContains(t, text, "<script")
	download(address.Path, http.StatusNotFound)
	params := address.Query()
	params.Set("expires", strconv.FormatInt(expiry+60, 10))
	download(address.Path+"?"+params.Encode(), http.StatusNotFound)
	download(guideURL(address.Path, time.Now().Add(-time.Minute)), http.StatusNotFound)
	t.Setenv("GVA_IDENTITY_ENCRYPTION_KEY", "")
	download(overview.Guide, http.StatusNotFound)
}
