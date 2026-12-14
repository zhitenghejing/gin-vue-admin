package sitecontrol

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"github.com/stretchr/testify/require"
)

func (f *autoFixture) code(t *testing.T, site Site) string {
	t.Helper()
	var activation vpnCode
	f.call(t, "site-control/vpn/code", map[string]string{"siteId": site.VPNSiteID}, &activation)
	return activation.Code
}

type pairReply struct {
	SiteID, RenewalToken, TunnelAddress string
	SiteAccess                          *struct {
		Version                                  int
		SiteID, TenantID, SiteName               string
		LocalOrigin, RemoteOrigin, ControlOrigin string
		ControlCaPem, AgentCertPem               string
		IngressCaPem, IngressCertPem             string
		Issuer                                   string
		GatewayKey, MobileKey, NotifyKey         string
		ExpiresAt                                time.Time
	}
}

func installRequest(t *testing.T, code string) (map[string]string, map[string]*ecdsa.PrivateKey) {
	t.Helper()
	keys := make(map[string]*ecdsa.PrivateKey)
	data := map[string]string{"code": code}
	for _, field := range []string{"csrPem", "agentCsrPem", "ingressCsrPem"} {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		keys[field] = key
		data[field] = testVPNCSR(t, key)
	}
	return data, keys
}

func readCertificate(t *testing.T, raw string) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode([]byte(raw))
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	return cert
}

func testMachine(t *testing.T, ca, client string) *tls.ConnectionState {
	t.Helper()
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM([]byte(ca)))
	leaf := readCertificate(t, client)
	chains, err := leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	require.NoError(t, err)
	return &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: chains}
}

func TestAutomaticEnrollmentValidatesAllKeysAndNeverExportsGatewaySecrets(t *testing.T) {
	f := automaticAPI(t)
	site := f.add(t)
	data, keys := installRequest(t, f.code(t, site))
	for _, bad := range []string{"", "bad", data["csrPem"], data["ingressCsrPem"]} {
		attempt := map[string]string{"code": data["code"], "csrPem": data["csrPem"], "agentCsrPem": bad, "ingressCsrPem": data["ingressCsrPem"]}
		require.NotZero(t, f.call(t, "site-vpn/enroll", attempt, nil))
	}
	var reply pairReply
	f.call(t, "site-vpn/enroll", data, &reply)
	require.NotZero(t, f.call(t, "site-vpn/enroll", data, nil))
	require.Equal(t, site.VPNSiteID, reply.SiteID)
	access := reply.SiteAccess
	require.NotNil(t, access)
	require.Equal(t, 1, access.Version)
	require.Equal(t, site.ID, access.SiteID)
	require.Equal(t, site.TenantID, access.TenantID)
	require.Equal(t, site.LocalOrigin, access.LocalOrigin)
	require.Equal(t, site.RemoteOrigin, access.RemoteOrigin)
	require.Len(t, access.GatewayKey, 43)
	require.NotEmpty(t, access.ControlOrigin)
	require.Equal(t, testIssuer, access.Issuer)
	client := readCertificate(t, access.AgentCertPem)
	require.True(t, keys["agentCsrPem"].PublicKey.Equal(client.PublicKey))
	require.Equal(t, access.ExpiresAt, client.NotAfter)
	req := httptest.NewRequest("GET", "https://control.example.test/", nil)
	req.TLS = testMachine(t, access.ControlCaPem, access.AgentCertPem)
	matched, err := f.api.service.AuthenticateSite(req, false)
	require.NoError(t, err)
	require.Equal(t, site.ID, matched.ID)
	require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(client.Raw)), matched.AgentFingerprint)
	_, err = f.api.service.AuthenticateSite(req, true)
	require.ErrorIs(t, err, ErrDenied)
	ingress := readCertificate(t, access.IngressCertPem)
	require.True(t, keys["ingressCsrPem"].PublicKey.Equal(ingress.PublicKey))
	require.Equal(t, access.ExpiresAt, ingress.NotAfter)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM([]byte(access.IngressCaPem)))
	_, err = ingress.Verify(x509.VerifyOptions{Roots: roots, DNSName: reply.TunnelAddress})
	require.NoError(t, err)
	require.NoError(t, ingress.VerifyHostname(strings.TrimPrefix(site.RemoteOrigin, "https://")))
	require.Error(t, ingress.VerifyHostname("client-controlled.example.com"))
	var wire map[string]any
	delete(data, "code")
	data["renewalToken"] = reply.RenewalToken
	f.call(t, "site-vpn/renew", data, &wire)
	raw, err := json.Marshal(wire)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "PRIVATE KEY")
	gateway, _ := f.clients.Load("gva-site-gateway-" + site.ID)
	require.NotContains(t, string(raw), gateway.(testRegistration).Secret)
	var overview map[string]any
	f.call(t, "site-control/overview", nil, &overview)
	raw, err = json.Marshal(overview)
	require.NoError(t, err)
	for _, value := range []string{reply.RenewalToken, access.GatewayKey} {
		require.NotContains(t, string(raw), value)
	}
}

func (f *autoFixture) pair(t *testing.T, site Site) (pairReply, map[string]string) {
	t.Helper()
	input, _ := installRequest(t, f.code(t, site))
	var paired pairReply
	f.call(t, "site-vpn/enroll", input, &paired)
	delete(input, "code")
	input["renewalToken"] = paired.RenewalToken
	return paired, input
}

func (f *autoFixture) grant(t *testing.T, site Site) Grant {
	t.Helper()
	ctx := t.Context()
	s := f.api.service
	require.NoError(t, s.SaveCustomerAssignments(ctx, 1, CustomerAssignmentsInput{TenantID: site.TenantID, AdminUserIDs: []uint{f.op.ID}, ExpectedAdminUserIDs: []uint{}}))
	ackReady(t, s, site.ID, []int64{7, 8})
	// Approve only the observed groups before granting scoped access.
	_, err := s.SaveSite(ctx, 1, SiteInput{ID: site.ID, Name: site.Name, AutoConnect: true, TenantID: site.TenantID, Consent: site.Consent, ApprovedGroupIDs: []int64{7}})
	require.NoError(t, err)
	ackReady(t, s, site.ID, []int64{7, 8})
	grant, err := s.SaveGrant(ctx, 1, GrantInput{PersonID: f.engineer.ID, SiteID: site.ID, Channel: Web, StartsAt: time.Now().Add(-time.Minute), EndsAt: time.Now().Add(time.Hour)})
	require.NoError(t, err)
	ackReady(t, s, site.ID, []int64{7, 8}, grant.ID)
	_, err = s.StartLaunch(ctx, f.op, site.ID)
	require.NoError(t, err)
	return grant
}

func TestAutomaticRenewalPreservesAccessAndReplacementRevokes(t *testing.T) {
	f := automaticAPI(t)
	ctx := t.Context()
	s := f.api.service
	site := f.add(t)
	first, req := f.pair(t, site)
	grant := f.grant(t, site)
	for _, name := range []string{"agentCsrPem", "ingressCsrPem", "csrPem"} {
		other, _ := installRequest(t, "")
		orig := req[name]
		req[name] = other[name]
		require.NotZero(t, f.call(t, "site-vpn/renew", req, nil))
		req[name] = orig
	}
	var early, rotated, retry pairReply
	f.call(t, "site-vpn/renew", req, &early)
	require.Equal(t, first.SiteAccess, early.SiteAccess)
	require.NoError(t, s.DB.Model(&siteInstallation{}).Where("site_id = ?", site.ID).Update("expires_at", time.Now().Add(time.Hour)).Error)
	f.call(t, "site-vpn/renew", req, &rotated)
	require.NotEqual(t, first.SiteAccess.AgentCertPem, rotated.SiteAccess.AgentCertPem)
	require.NotEqual(t, first.SiteAccess.IngressCertPem, rotated.SiteAccess.IngressCertPem)
	require.Equal(t, first.SiteAccess.IngressCaPem, rotated.SiteAccess.IngressCaPem)
	root := readCertificate(t, rotated.SiteAccess.IngressCaPem)
	require.True(t, root.MaxPathLenZero)
	require.True(t, root.PermittedDNSDomainsCritical)
	require.Equal(t, []string{strings.TrimPrefix(site.RemoteOrigin, "https://")}, root.PermittedDNSDomains)
	require.Len(t, root.PermittedIPRanges, 1)
	require.Equal(t, site.TunnelAddress+"/32", root.PermittedIPRanges[0].String())
	require.True(t, root.NotAfter.After(time.Now().AddDate(1, 0, 0)))
	require.Equal(t, first.SiteAccess.GatewayKey, rotated.SiteAccess.GatewayKey)
	f.call(t, "site-vpn/renew", req, &retry)
	require.Equal(t, rotated.SiteAccess, retry.SiteAccess)
	_, err := s.StartLaunch(ctx, f.op, site.ID)
	require.NoError(t, err)
	history, total, err := s.GrantHistory(ctx, grant.ID, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.True(t, history[0].Active)
	probe := httptest.NewRequest("GET", "https://control.example.test/", nil)
	probe.TLS = testMachine(t, first.SiteAccess.ControlCaPem, first.SiteAccess.AgentCertPem)
	_, err = s.AuthenticateSite(probe, false)
	require.ErrorIs(t, err, ErrDenied)
	probe.TLS = testMachine(t, rotated.SiteAccess.ControlCaPem, rotated.SiteAccess.AgentCertPem)
	_, err = s.AuthenticateSite(probe, false)
	require.NoError(t, err)
	replacement, _ := f.pair(t, site)
	require.NotEqual(t, rotated.SiteAccess.GatewayKey, replacement.SiteAccess.GatewayKey)
	require.NotEqual(t, rotated.SiteAccess.IngressCaPem, replacement.SiteAccess.IngressCaPem)
	require.NotZero(t, f.call(t, "site-vpn/renew", req, nil))
	_, err = s.AuthenticateSite(probe, false)
	require.ErrorIs(t, err, ErrDenied)
	_, err = s.StartLaunch(ctx, f.op, site.ID)
	require.Error(t, err)
	history, total, err = s.GrantHistory(ctx, grant.ID, 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.False(t, history[0].Active)
}

func TestAutomaticEnrollmentSeparatesServiceChannelKeys(t *testing.T) {
	f := automaticAPI(t)
	site := f.add(t)
	first, req := f.pair(t, site)
	a := first.SiteAccess
	require.Len(t, a.MobileKey, 43)
	require.Len(t, a.NotifyKey, 43)
	require.NotEqual(t, a.GatewayKey, a.MobileKey)
	require.NotEqual(t, a.GatewayKey, a.NotifyKey)
	require.NotEqual(t, a.MobileKey, a.NotifyKey)
	var row siteInstallation
	require.NoError(t, f.api.service.DB.First(&row, "site_id = ?", site.ID).Error)
	for _, secret := range []string{a.GatewayKey, a.MobileKey, a.NotifyKey, "PRIVATE KEY"} {
		require.NotContains(t, row.Sealed, secret)
	}
	require.NoError(t, f.api.service.DB.Model(&row).Update("expires_at", time.Now().Add(time.Hour)).Error)
	var next pairReply
	f.call(t, "site-vpn/renew", req, &next)
	require.Equal(t, a.MobileKey, next.SiteAccess.MobileKey)
	require.Equal(t, a.NotifyKey, next.SiteAccess.NotifyKey)
}

func TestAutomaticRootIsVerifiableAndRollsOnlyWithExplicitCode(t *testing.T) {
	f := automaticAPI(t)
	site := f.add(t)
	first, req := f.pair(t, site)
	var status map[string]any
	f.call(t, "site-control/vpn/status?siteId="+site.VPNSiteID, nil, &status)
	root := readCertificate(t, first.SiteAccess.IngressCaPem)
	require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(root.Raw)), status["ingressCaFingerprint"])
	require.Equal(t, root.NotAfter.Format(time.RFC3339), status["ingressCaExpiresAt"])
	require.Equal(t, testIssuer, status["issuer"])
	// Move just the installation's root into its final certificate period.
	db := f.api.service.DB
	var row siteInstallation
	require.NoError(t, db.First(&row, "site_id = ?", site.ID).Error)
	runtime, err := (&system.IdentityService{}).Runtime()
	require.NoError(t, err)
	var old gatewayMaterial
	require.NoError(t, runtime.OpenSiteGateway(row.binding(), row.Sealed, &old))
	signer, err := x509.ParseECPrivateKey(old.IngressSigningKey)
	require.NoError(t, err)
	root.NotAfter = time.Now().UTC().Truncate(time.Second).Add(60 * 24 * time.Hour)
	der, err := x509.CreateCertificate(rand.Reader, root, root, &signer.PublicKey, signer)
	require.NoError(t, err)
	old.IngressCA = certPEM(der)
	row.Sealed, err = runtime.SealSiteGateway(row.binding(), old)
	require.NoError(t, err)
	row.ExpiresAt = time.Now().UTC().Add(time.Hour)
	require.NoError(t, db.Save(&row).Error)
	var renewed pairReply
	f.call(t, "site-vpn/renew", req, &renewed)
	require.Equal(t, old.IngressCA, renewed.SiteAccess.IngressCaPem)
	require.Equal(t, root.NotAfter, renewed.SiteAccess.ExpiresAt)
	req["code"] = f.code(t, site)
	delete(req, "renewalToken")
	var repaired pairReply
	f.call(t, "site-vpn/enroll", req, &repaired)
	require.NotEqual(t, old.IngressCA, repaired.SiteAccess.IngressCaPem)
	require.Equal(t, first.SiteAccess.GatewayKey, repaired.SiteAccess.GatewayKey)
	require.True(t, repaired.SiteAccess.ExpiresAt.After(root.NotAfter))
}
