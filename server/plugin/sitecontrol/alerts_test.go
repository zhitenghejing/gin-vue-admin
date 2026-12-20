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

func TestAlertSenderAcrossPublicAndVPN(t *testing.T) {
	ctx := t.Context()
	s := openService(t)
	s.onCall = &callGateway{}
	raw := []byte("agent of mapped installation")
	sum := sha256.Sum256(raw)
	site := newSite(t, s, hex.EncodeToString(sum[:]), credentialDigest("gateway"))
	other := newSite(t, s, credentialDigest("other-agent"), credentialDigest("other-gateway"))
	require.NoError(t, s.saveOnCall(ctx, 1, testPolicy(site.TenantID)))
	vpn := vpnManagedSite{ID: uuid.NewString(), TunnelAddress: "10.253.17.12", TenantID: site.TenantID, Name: "VPN alias"}
	require.NoError(t, s.DB.Create(&vpn).Error)
	require.NoError(t, s.DB.Create(&siteInstallation{SiteID: site.ID, VPNID: vpn.ID, Address: vpn.TunnelAddress}).Error)
	cfg := &vpnConfig{managed: &vpnManagedCCD{}}
	old, err := s.issueAlertToken(ctx, cfg, 1, vpn.ID)
	require.NoError(t, err)
	key, err := s.issueAlertToken(ctx, cfg, 1, site.ID)
	require.NoError(t, err)
	otherKey, err := s.issueAlertToken(ctx, nil, 1, other.ID)
	require.NoError(t, err)
	engine := gin.New()
	api := API{service: s, vpn: cfg}
	engine.POST("/ingest", api.ingestAlert)
	incident := uuid.NewString()
	start := time.Now().Unix() - 100
	push := func(token string, tunnel, certified, recovered bool) int {
		body, err := json.Marshal(map[string]any{
			"incident_id": incident, "severity": 1, "rule_name": "同名告警", "trigger_time": start,
			"is_recovered": recovered, "recover_time": start + 30, "siteId": other.ID, "tenantId": other.TenantID, "siteName": "伪造", "ingress": "vpn",
		})
		require.NoError(t, err)
		req := httptest.NewRequest("POST", "https://ingest.invalid/ingest", bytes.NewReader(body))
		req.Header.Set("X-Forwarded-For", vpn.TunnelAddress)
		req.Header.Set("X-Alert-Ingress", "vpn")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if tunnel {
			req = WithAlertListener(req, true)
		}
		if certified {
			cert := &x509.Certificate{Raw: raw, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
			req.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec.Code
	}
	require.Equal(t, 401, push("", true, false, false))
	require.Equal(t, 401, push(old, false, false, false))
	require.Equal(t, 401, push(otherKey, true, true, false))
	require.Equal(t, 204, push(key, false, false, false))
	page, err := s.alerts(ctx, alertQuery{Keyword: site.ID, Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, page.List, 1)
	row := page.List[0]
	require.Equal(t, site.Name, row.SiteName)
	require.Equal(t, site.TenantID, row.TenantID)
	require.Equal(t, "public", row.FirstIngress)
	require.Equal(t, "pending", row.CallStatus)
	call, err := s.claimCall(ctx, row.ID, time.Now().UTC())
	require.NoError(t, err)
	require.NotEmpty(t, call.CallID)
	require.Equal(t, 204, push(key, true, true, false))
	require.Equal(t, 204, push("", true, true, true))
	require.Equal(t, 204, push(otherKey, false, false, false))
	page, err = s.alerts(ctx, alertQuery{Keyword: site.Name, Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, page.List, 2)
	after := loadCallAlert(t, s, row.ID)
	require.Equal(t, "public", after.FirstIngress)
	require.Equal(t, "vpn", after.LastIngress)
	require.Equal(t, "stopped", after.CallStatus)
	require.Equal(t, start+30, *after.RecoveredAt)
	require.Len(t, after.Calls, 1)
	// A legacy VPN-keyed firing event must not get a second call after upgrading.
	incident = uuid.NewString()
	legacy, err := (nightingaleAlert{IncidentID: incident, Severity: 1, RuleName: "原有报警", TriggerTime: start}).message(vpn.ID, Tenant{ID: site.TenantID})
	require.NoError(t, err)
	require.NoError(t, s.saveAlert(ctx, legacy))
	require.Equal(t, 204, push(key, false, false, false))
	require.Equal(t, 204, push("", true, true, true))
	page, err = s.alerts(ctx, alertQuery{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, page.List, 3)
	require.Equal(t, "stopped", loadCallAlert(t, s, legacy.ID).CallStatus)
	require.NoError(t, s.DB.Delete(&vpn).Error)
	require.Equal(t, 401, push(key, false, false, false))
}

func TestDirectAlertKeyDoesNotDependOnVPN(t *testing.T) {
	s := openService(t)
	site := newSite(t, s, credentialDigest("agent"), credentialDigest("gateway"))
	key, err := s.issueAlertToken(t.Context(), nil, 1, site.ID)
	require.NoError(t, err)
	r := httptest.NewRequest("POST", "/ingest", nil)
	r.Header.Set("Authorization", "Bearer "+key)
	api := API{service: s}
	sender, err := api.alertSource(r)
	require.NoError(t, err)
	require.Equal(t, site.ID, sender.SiteID)
	require.Equal(t, site.TenantID, sender.Tenant.ID)
	r.Header.Add("Authorization", "Bearer "+key)
	_, err = api.alertSource(r)
	require.ErrorIs(t, err, ErrDenied)
	r.Header.Set("Authorization", "Bearer "+key)
	require.NoError(t, s.deleteSite(t.Context(), nil, nil, 1, removalRequest{ID: site.ID, TenantID: site.TenantID}))
	_, err = api.alertSource(r)
	require.Error(t, err)
}

func TestAlertSenderVPNRebind(t *testing.T) {
	ctx := t.Context()
	s := openService(t)
	s.onCall = &callGateway{}
	site := newSite(t, s, credentialDigest("agent"), credentialDigest("gateway"))
	require.NoError(t, s.saveOnCall(ctx, 1, testPolicy(site.TenantID)))
	cfg := &vpnConfig{managed: &vpnManagedCCD{}}
	oldID := uuid.NewString()
	require.NoError(t, s.DB.Create(&siteInstallation{SiteID: site.ID, VPNID: oldID, Address: "10.253.17.12"}).Error)
	event := nightingaleAlert{IncidentID: uuid.NewString(), Severity: 1, RuleName: "原有报警", TriggerTime: time.Now().Unix() - 100}
	tenant := Tenant{ID: site.TenantID}
	legacy, err := event.message(oldID, tenant)
	require.NoError(t, err)
	require.NoError(t, s.saveAlert(ctx, legacy))
	other := event
	other.IncidentID = uuid.NewString()
	unrelated, err := other.message(oldID, tenant)
	require.NoError(t, err)
	require.NoError(t, s.saveAlert(ctx, unrelated))
	require.NoError(t, disconnectInstallation(s.DB, oldID, 1))
	direct, err := s.issueAlertToken(ctx, cfg, 1, site.ID)
	require.NoError(t, err)
	vpn := vpnManagedSite{ID: uuid.NewString(), TunnelAddress: "10.253.17.13", TenantID: site.TenantID, Name: "Rebound"}
	require.NoError(t, s.DB.Create(&vpn).Error)
	require.NoError(t, reconnectInstallation(s.DB, vpn))
	req := httptest.NewRequest("POST", "/ingest", nil)
	req.Header.Set("Authorization", "Bearer "+direct)
	api := API{service: s, vpn: cfg}
	_, err = api.alertSource(req)
	require.NoError(t, err)
	key, err := s.issueAlertToken(ctx, cfg, 1, vpn.ID)
	require.NoError(t, err)
	t.Run("rotate", func(t *testing.T) {
		_, err := api.alertSource(req)
		require.Error(t, err)
	})
	req.Header.Set("Authorization", "Bearer "+key)
	sender, err := api.alertSource(req)
	require.NoError(t, err)
	require.Equal(t, site.ID, sender.SiteID)
	row, err := event.message(sender.SiteID, sender.Tenant)
	require.NoError(t, err)
	row.legacyVPNID = sender.VPNID
	require.NoError(t, s.saveAlert(ctx, row))
	var count int64
	require.NoError(t, s.DB.Model(&alertMessage{}).Count(&count).Error)
	require.EqualValues(t, 2, count)
	now := time.Now().Unix()
	row.RecoveredAt = &now
	require.NoError(t, s.saveAlert(ctx, row))
	require.Equal(t, "stopped", loadCallAlert(t, s, legacy.ID).CallStatus)
	require.Equal(t, "pending", loadCallAlert(t, s, unrelated.ID).CallStatus)
}
