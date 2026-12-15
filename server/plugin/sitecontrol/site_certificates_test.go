package sitecontrol

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/yeka/zip"
)

func TestSiteIssuerConfiguration(t *testing.T) {
	a, b := vpnConfigForTest(t, nil), vpnConfigForTest(t, nil)
	off, err := loadSiteCertificateIssuer(a.CACertFile, "")
	require.NoError(t, err)
	require.False(t, off.available())
	_, err = loadSiteCertificateIssuer(a.CACertFile, b.CAKeyFile)
	require.Error(t, err)
	require.NoError(t, os.Chmod(a.CAKeyFile, 0644))
	_, err = loadSiteCertificateIssuer(a.CACertFile, a.CAKeyFile)
	require.Error(t, err)
}

func TestSiteCertificateIssuance(t *testing.T) {
	ctx := t.Context()
	s := openService(t)
	cfg := vpnConfigForTest(t, nil)
	issuer, err := loadSiteCertificateIssuer(cfg.CACertFile, cfg.CAKeyFile)
	require.NoError(t, err)
	_, admin := newEngineer(t, s)
	api := API{service: s, certIssuer: issuer, admins: operatorPolicy{users: map[uint]bool{admin.ID: true}}}
	tenant, err := s.SaveTenant(ctx, admin.ID, Tenant{Name: "test customer"})
	require.NoError(t, err)
	issue := func(id uint, tenantID string) SiteCertificateBundle {
		t.Helper()
		r := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(r)
		c.Request = httptest.NewRequest("POST", "/site-control/site/certificates", strings.NewReader(fmt.Sprintf(`{"tenantId":%q}`, tenantID)))
		c.Set("claims", &request.CustomClaims{BaseClaims: request.BaseClaims{ID: id, AuthorityId: admin.authorityID}, SessionID: admin.SessionID})
		api.issueSiteCertificates(c)
		require.Equal(t, "no-store", r.Header().Get("Cache-Control"))
		var result struct {
			Code int
			Data SiteCertificateBundle
		}
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &result))
		if id == admin.ID && tenantID == tenant.ID {
			require.Zero(t, result.Code)
		} else {
			require.NotZero(t, result.Code)
			require.Empty(t, result.Data.Password)
			require.Empty(t, result.Data.Archive)
		}
		return result.Data
	}
	issue(admin.ID+1, tenant.ID)
	issue(admin.ID, uuid.NewString())
	issue(admin.ID, "bad")
	pair := issue(admin.ID, tenant.ID)
	require.Equal(t, tenant.ID, pair.TenantID)
	require.GreaterOrEqual(t, len(pair.Password), 24)
	require.NotContains(t, string(pair.Archive), "PRIVATE KEY")
	require.NotContains(t, string(pair.Archive), pair.Password)
	require.False(t, pair.ExpiresAt.After(cfg.ca.NotAfter))
	var events []Audit
	require.NoError(t, s.DB.Where("action = ?", "site.certificates.issue").Find(&events).Error)
	require.Len(t, events, 1)
	require.Equal(t, pair.ID, events[0].RequestID)
	require.Equal(t, admin.ID, events[0].ActorID)
	reader, err := zip.NewReader(bytes.NewReader(pair.Archive), int64(len(pair.Archive)))
	require.NoError(t, err)
	files := map[string][]byte{}
	for _, file := range reader.File {
		require.True(t, file.IsEncrypted())
		file.SetPassword("wrong")
		_, err = file.Open()
		require.Error(t, err)
		file.SetPassword(pair.Password)
		stream, err := file.Open()
		require.NoError(t, err)
		files[file.Name], err = io.ReadAll(stream)
		require.NoError(t, err)
		require.NoError(t, stream.Close())
	}
	require.Len(t, files, 6)
	require.Equal(t, cfg.caPEM, string(files["ca.crt"]))
	var meta issuedSitePair
	require.NoError(t, json.Unmarshal(files["fingerprints.json"], &meta))
	require.Equal(t, pair.issuedSitePair, meta)
	require.NotEqual(t, files["agent.key"], files["gateway.key"])
	input := SiteInput{TenantID: tenant.ID, Name: "example", RemoteOrigin: "https://example.invalid", Consent: "approved", AgentFingerprint: pair.AgentFingerprint, GatewayFingerprint: pair.GatewayFingerprint}
	other, err := s.SaveTenant(ctx, admin.ID, Tenant{Name: "another customer"})
	require.NoError(t, err)
	invalid := input
	invalid.TenantID = other.ID
	_, err = s.SaveSite(ctx, admin.ID, invalid)
	require.ErrorIs(t, err, errSiteCertificatePair)
	invalid = input
	invalid.AgentFingerprint, invalid.GatewayFingerprint = input.GatewayFingerprint, input.AgentFingerprint
	_, err = s.SaveSite(ctx, admin.ID, invalid)
	require.ErrorIs(t, err, errSiteCertificatePair)
	site, err := s.SaveSite(ctx, admin.ID, input)
	require.NoError(t, err)
	next := issue(admin.ID, tenant.ID)
	require.NotEqual(t, pair.Password, next.Password)
	require.NotEqual(t, pair.AgentFingerprint, next.AgentFingerprint)
	for role, fp := range map[string]string{"agent": pair.AgentFingerprint, "gateway": pair.GatewayFingerprint} {
		cert, err := tls.X509KeyPair(files[role+".crt"], files[role+".key"])
		require.NoError(t, err)
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		require.NoError(t, err)
		require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(leaf.Raw)), fp)
		require.False(t, leaf.IsCA)
		require.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, leaf.ExtKeyUsage)
		require.Equal(t, pair.ExpiresAt, leaf.NotAfter)
		roots := x509.NewCertPool()
		roots.AddCert(cfg.ca)
		chains, err := leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
		require.NoError(t, err)
		req := httptest.NewRequest("GET", "https://example.invalid", nil)
		req.TLS = &tls.ConnectionState{VerifiedChains: chains, PeerCertificates: []*x509.Certificate{leaf}}
		actual, err := s.AuthenticateSite(req, role == "gateway")
		require.NoError(t, err)
		require.Equal(t, site.ID, actual.ID)
		_, err = s.AuthenticateSite(req, role != "gateway")
		require.ErrorIs(t, err, ErrDenied)
	}
	input.ID = site.ID
	input.AgentFingerprint = next.AgentFingerprint
	_, err = s.SaveSite(ctx, admin.ID, input)
	require.ErrorIs(t, err, errSiteCertificatePair)
	input.GatewayFingerprint = next.GatewayFingerprint
	require.NoError(t, s.DB.Model(&issuedSitePair{}).Where("id = ?", next.ID).Update("expires_at", time.Now().Add(-time.Hour)).Error)
	_, err = s.SaveSite(ctx, admin.ID, input)
	require.ErrorIs(t, err, errSiteCertificatePair)
}
