package sitecontrol

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func vpnConfigForTest(t *testing.T, sites map[string]string) *vpnConfig {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	now := time.Now()
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(10), Subject: pkix.Name{CommonName: "VPN test CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(365 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	certBytes, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	require.NoError(t, err)
	keyBytes, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	dir := t.TempDir()
	caFile, keyFile := filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key")
	require.NoError(t, os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certBytes}), 0600))
	require.NoError(t, os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyBytes}), 0600))
	input := vpnFileConfig{
		RemoteHost: "vpn.example.com", RemotePort: 1194, Protocol: "udp", ServerName: "vpn.example.com",
		CACertFile: caFile, CAKeyFile: keyFile, Sites: sites,
	}
	configBytes, err := json.Marshal(input)
	require.NoError(t, err)
	configPath := filepath.Join(dir, "settings.json")
	require.NoError(t, os.WriteFile(configPath, configBytes, 0600))
	config, err := loadVPNConfig(configPath)
	require.NoError(t, err)
	return config
}

func testVPNCSR(t *testing.T, key *ecdsa.PrivateKey) string {
	t.Helper()
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject:  pkix.Name{CommonName: "client-controlled.example.com"},
		DNSNames: []string{"client-controlled.example.com"},
	}, key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

func TestVPNConfigurationRejectsUnsupportedConnectionParameters(t *testing.T) {
	const siteID = "92dfd7e1-2e7a-4791-8445-126425cbb4a0"
	config := vpnConfigForTest(t, map[string]string{siteID: "10.253.17.10"})
	for name, change := range map[string]func(*vpnFileConfig){
		"public tunnel address": func(input *vpnFileConfig) { input.Sites = map[string]string{siteID: "203.0.113.10"} },
		"invalid VPN hostname":  func(input *vpnFileConfig) { input.RemoteHost = "vpn..example.org" },
		"noncanonical site ID":  func(input *vpnFileConfig) { input.Sites = map[string]string{strings.ToUpper(siteID): "10.253.17.10"} },
	} {
		t.Run(name, func(t *testing.T) {
			input := config.vpnFileConfig
			change(&input)
			data, err := json.Marshal(input)
			require.NoError(t, err)
			path := filepath.Join(t.TempDir(), "invalid.json")
			require.NoError(t, os.WriteFile(path, data, 0600))
			_, err = loadVPNConfig(path)
			require.Error(t, err)
		})
	}
}

func TestVPNEnrollmentAndRenewalAreSiteAndKeyBound(t *testing.T) {
	service := openService(t)
	require.NoError(t, service.DB.AutoMigrate(&vpnEnrollment{}))
	ctx := context.Background()
	site := newSite(t, service, strings.Repeat("a", 64), strings.Repeat("b", 64))
	other := newSite(t, service, strings.Repeat("c", 64), strings.Repeat("d", 64))
	config := vpnConfigForTest(t, map[string]string{site.ID: "10.253.17.10"})

	status, err := service.vpnStatus(ctx, nil, site.ID)
	require.NoError(t, err)
	require.False(t, status.Available)
	status, err = service.vpnStatus(ctx, config, site.ID)
	require.NoError(t, err)
	require.True(t, status.Available)
	require.False(t, status.Enrolled)
	require.False(t, status.GatewayHealthy)

	_, err = service.issueVPNCode(ctx, config, 1, other.ID)
	require.ErrorIs(t, err, ErrUnavailable)
	old, err := service.issueVPNCode(ctx, config, 1, site.ID)
	require.NoError(t, err)
	pair, err := service.issueVPNCode(ctx, config, 1, site.ID)
	require.NoError(t, err)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	csr := testVPNCSR(t, key)
	_, err = service.enrollVPN(ctx, config, old.Code, site.ID, csr)
	require.ErrorIs(t, err, ErrDenied)
	_, err = service.enrollVPN(ctx, config, pair.Code, site.ID, "not a CSR")
	require.ErrorIs(t, err, ErrInvalid)

	_, err = service.enrollVPN(ctx, config, pair.Code, other.ID, csr)
	require.ErrorIs(t, err, ErrDenied)

	profile, err := service.enrollVPN(ctx, config, pair.Code, site.ID, csr)
	require.NoError(t, err)
	require.Equal(t, site.ID, profile.SiteID)
	require.Equal(t, "10.253.17.10", profile.TunnelAddress)
	require.NotEmpty(t, profile.RenewalToken)
	leafPEM, _ := pem.Decode([]byte(profile.CertificatePEM))
	require.NotNil(t, leafPEM)
	leaf, err := x509.ParseCertificate(leafPEM.Bytes)
	require.NoError(t, err)
	require.Equal(t, site.ID, leaf.Subject.CommonName)
	require.Empty(t, leaf.DNSNames)
	require.False(t, leaf.IsCA)
	require.Equal(t, &key.PublicKey, leaf.PublicKey)
	require.Equal(t, profile.ExpiresAt, leaf.NotAfter)
	var audit Audit
	require.NoError(t, service.DB.First(&audit, "site_id = ? AND action = ?", site.ID, "vpn.enroll").Error)
	require.Equal(t, leaf.SerialNumber.Text(16), audit.RequestID)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM([]byte(profile.CAPEM)))
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	require.NoError(t, err)
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	require.Error(t, err)
	_, err = service.enrollVPN(ctx, config, pair.Code, site.ID, csr)
	require.ErrorIs(t, err, ErrDenied)

	ackReady(t, service, site.ID, []int64{1})
	status, err = service.vpnStatus(ctx, config, site.ID)
	require.NoError(t, err)
	require.True(t, status.Enrolled)
	require.True(t, status.Healthy)
	require.True(t, status.GatewayHealthy)
	require.Equal(t, profile.ExpiresAt, *status.ExpiresAt)

	otherKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	otherCSR := testVPNCSR(t, otherKey)
	_, err = service.renewVPN(ctx, config, profile.RenewalToken, otherCSR)
	require.ErrorIs(t, err, ErrDenied)
	unchanged, err := service.renewVPN(ctx, config, profile.RenewalToken, csr)
	require.NoError(t, err)
	require.Equal(t, profile.CertificatePEM, unchanged.CertificatePEM)
	require.Empty(t, unchanged.RenewalToken)

	replacement, err := service.issueVPNCode(ctx, config, 1, site.ID)
	require.NoError(t, err)
	require.NoError(t, service.DB.Model(&vpnEnrollment{}).Where("site_id = ?", site.ID).
		Update("expires_at", time.Now().Add(time.Hour)).Error)
	renewed, err := service.renewVPN(ctx, config, profile.RenewalToken, csr)
	require.NoError(t, err)
	require.NotEqual(t, profile.CertificatePEM, renewed.CertificatePEM)
	retry, err := service.renewVPN(ctx, config, profile.RenewalToken, csr)
	require.NoError(t, err)
	require.Equal(t, renewed.CertificatePEM, retry.CertificatePEM)
	renewedPEM, _ := pem.Decode([]byte(renewed.CertificatePEM))
	require.NotNil(t, renewedPEM)
	newLeaf, err := x509.ParseCertificate(renewedPEM.Bytes)
	require.NoError(t, err)
	var renewalAudit Audit
	require.NoError(t, service.DB.First(&renewalAudit, "site_id = ? AND action = ?", site.ID, "vpn.renew").Error)
	require.Equal(t, newLeaf.SerialNumber.Text(16), renewalAudit.RequestID)

	replaced, err := service.enrollVPN(ctx, config, replacement.Code, site.ID, otherCSR)
	require.NoError(t, err)
	require.NotEqual(t, profile.RenewalToken, replaced.RenewalToken)
	_, err = service.renewVPN(ctx, config, profile.RenewalToken, csr)
	require.ErrorIs(t, err, ErrDenied)
}

func TestVPNPublicHTTPContractAndExpiredCode(t *testing.T) {
	service := openService(t)
	require.NoError(t, service.DB.AutoMigrate(&vpnEnrollment{}))
	site := newSite(t, service, strings.Repeat("a", 64), strings.Repeat("b", 64))
	cfg := vpnConfigForTest(t, map[string]string{site.ID: "10.253.17.10"})
	_, operator := newEngineer(t, service)
	api := API{service: service, vpn: cfg, admins: map[uint]bool{operator.ID: true}}
	engine := gin.New()
	asUser := func(c *gin.Context) {
		id := operator.ID
		if c.GetHeader("X-Test-Role") == "viewer" {
			id++
		}
		c.Set("claims", &request.CustomClaims{BaseClaims: request.BaseClaims{ID: id}, SessionID: operator.SessionID})
	}
	engine.POST("/site-control/vpn/code", asUser, api.createVPNCode)
	engine.POST("/site-vpn/enroll", api.vpnEnroll)
	engine.POST("/site-vpn/renew", api.vpnRenew)

	post := func(path, role string, input any, dst any) int {
		t.Helper()
		body, err := json.Marshal(input)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", role)
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, req)
		require.Equal(t, http.StatusOK, recorder.Code)
		require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
		var envelope struct {
			Code int             `json:"code"`
			Data json.RawMessage `json:"data"`
		}
		require.NoError(t, json.NewDecoder(recorder.Body).Decode(&envelope))
		if envelope.Code == 0 && dst != nil {
			require.NoError(t, json.Unmarshal(envelope.Data, dst))
		}
		return envelope.Code
	}

	input := map[string]string{"siteId": site.ID}
	var pair vpnCode
	require.NotZero(t, post("/site-control/vpn/code", "viewer", input, &pair))
	require.Zero(t, post("/site-control/vpn/code", "admin", input, &pair))
	require.NoError(t, service.DB.Model(&vpnEnrollment{}).Where("site_id = ?", site.ID).
		Update("code_expires_at", time.Now().Add(-time.Minute)).Error)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	csr := testVPNCSR(t, key)
	require.NotZero(t, post("/site-vpn/enroll", "", map[string]string{"code": pair.Code, "csrPem": csr}, nil))
	require.Zero(t, post("/site-control/vpn/code", "admin", input, &pair))
	var profile vpnProfile
	require.Zero(t, post("/site-vpn/enroll", "", map[string]string{"code": pair.Code, "csrPem": csr}, &profile))
	require.Equal(t, site.ID, profile.SiteID)
	require.NotEmpty(t, profile.RenewalToken)
	renew := map[string]string{"renewalToken": profile.RenewalToken, "csrPem": csr}
	require.Zero(t, post("/site-vpn/renew", "", renew, nil))
	require.NoError(t, service.DB.Model(&vpnEnrollment{}).Where("site_id = ?", site.ID).
		Update("expires_at", time.Now().Add(-time.Minute)).Error)
	require.NotZero(t, post("/site-vpn/renew", "", renew, nil))
}
