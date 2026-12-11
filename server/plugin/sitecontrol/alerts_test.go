package sitecontrol

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestNightingaleAlertWebhookAuthenticatesDeduplicatesAndRecovers(t *testing.T) {
	ctx := context.Background()
	service := openService(t)
	first := newSite(t, service, credentialDigest("first-agent"), credentialDigest("first-gateway"))
	second := newSite(t, service, credentialDigest("second-agent"), credentialDigest("second-gateway"))
	_, err := service.SaveTenant(ctx, 1, Tenant{ID: first.TenantID, Name: "现场数据库 % 测试"})
	require.NoError(t, err)
	cfg := vpnConfigForTest(t, map[string]string{first.ID: "10.253.17.10", second.ID: "10.253.17.11"})
	api := API{service: service, vpn: cfg}
	engine := gin.New()
	engine.POST("/site-control/alerts/ingest", api.ingestAlert)

	old, err := service.issueAlertToken(ctx, cfg, 1, first.ID)
	require.NoError(t, err)
	token, err := service.issueAlertToken(ctx, cfg, 1, first.ID)
	require.NoError(t, err)
	other, err := service.issueAlertToken(ctx, cfg, 1, second.ID)
	require.NoError(t, err)
	start := time.Now().Unix() - 600
	incident := uuid.NewString()
	push := func(secret string, severity int, recovery bool, site string) int {
		body, err := json.Marshal(map[string]any{
			"incident_id": incident, "severity": severity, "rule_name": "磁盘剩余空间不足",
			"target_ident": "192.168.1.10", "tags": []string{"device_name=Database-A", "device_type=服务器"},
			"annotations":        map[string]string{"summary": "磁盘空间 5%", "description": "检查数据库日志"},
			"first_trigger_time": start, "trigger_time": start, "recover_time": start + 180,
			"is_recovered": recovery, "siteId": site, "customerName": "伪造名称",
		})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/site-control/alerts/ingest", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+secret)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec.Code
	}
	require.Equal(t, http.StatusUnauthorized, push(old, 1, false, first.ID))
	require.Equal(t, http.StatusUnauthorized, push("", 1, false, first.ID))
	require.Equal(t, http.StatusBadRequest, push(token, 0, false, first.ID))
	require.Equal(t, http.StatusNoContent, push(token, 3, false, first.ID))
	empty, err := service.alerts(ctx, alertQuery{Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.Empty(t, empty.List)
	require.Equal(t, http.StatusNoContent, push(token, 1, false, second.ID))
	require.Equal(t, http.StatusNoContent, push(token, 1, false, second.ID))
	require.Equal(t, http.StatusNoContent, push(other, 2, false, first.ID))

	query := alertQuery{Keyword: "database-a", Severity: 1, Status: "firing", Read: "unread", Page: 1, PageSize: 20}
	result, err := service.alerts(ctx, query)
	require.NoError(t, err)
	require.EqualValues(t, 1, result.Total)
	row := result.List[0]
	require.Equal(t, first.ID, row.SiteID)
	require.Equal(t, first.TenantID, row.TenantID)
	require.Equal(t, "现场数据库 % 测试", row.CustomerName)
	require.Equal(t, "服务器", row.DeviceType)
	require.Equal(t, "磁盘空间 5%", row.Summary)
	require.NoError(t, service.markAlertsRead(ctx, 1, []string{row.ID}))
	require.NoError(t, service.handleAlert(ctx, 1, "值班工程师", alertHandling{
		ID: row.ID, RootCause: "日志过大", Handling: "已归档日志", FollowUp: "调整保留周期",
	}))
	require.Equal(t, http.StatusNoContent, push(token, 1, true, second.ID))
	require.Equal(t, http.StatusNoContent, push(token, 1, false, second.ID))

	result, err = service.alerts(ctx, alertQuery{
		Keyword: "5%", Status: "recovered", Read: "read", From: start, To: start + 1, Page: 1, PageSize: 1,
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, result.Total)
	recovered := result.List[0]
	require.Equal(t, row.ID, recovered.ID)
	require.Equal(t, start+180, *recovered.RecoveredAt)
	require.NotNil(t, recovered.ReadAt)
	require.Equal(t, "值班工程师", recovered.HandlerName)
	require.Equal(t, "日志过大", recovered.RootCause)
	require.Equal(t, "已归档日志", recovered.Handling)
	require.Equal(t, "调整保留周期", recovered.FollowUp)
	result, err = service.alerts(ctx, alertQuery{Keyword: "_", Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.Empty(t, result.List)
	result, err = service.alerts(ctx, alertQuery{Severity: 2, Status: "firing", Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.Len(t, result.List, 1)
	require.Equal(t, second.ID, result.List[0].SiteID)
}

func TestNightingaleLegacyWebhookAndVerifiedSiteCertificate(t *testing.T) {
	ctx := context.Background()
	service := openService(t)
	raw := []byte("test agent leaf")
	sum := sha256.Sum256(raw)
	site := newSite(t, service, hex.EncodeToString(sum[:]), credentialDigest("gateway"))
	api := API{service: service}
	engine := gin.New()
	engine.POST("/site-control/alerts/ingest", api.ingestAlert)
	start := time.Now().Unix() - 900
	for _, recovery := range []bool{true, false} {
		body, err := json.Marshal(nightingaleAlert{Hash: "legacy-hash", RuleName: "同一故障", Severity: 2,
			FirstTriggerTime: start, TriggerTime: start, LastEvalTime: start + 600, IsRecovered: recovery})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/site-control/alerts/ingest", bytes.NewReader(body))
		cert := &x509.Certificate{Raw: raw, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Minute)}
		req.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	}
	result, err := service.alerts(ctx, alertQuery{Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.Len(t, result.List, 1)
	require.Equal(t, site.ID, result.List[0].SiteID)
	require.Equal(t, start+600, *result.List[0].RecoveredAt)
}
