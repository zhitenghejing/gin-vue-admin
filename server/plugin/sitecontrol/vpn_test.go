package sitecontrol

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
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

func TestVPNManagedSiteRegistersAddressAndIssuesOneTimeCode(t *testing.T) {
	service := openService(t)
	ctx := context.Background()
	tenant, err := service.SaveTenant(ctx, 1, Tenant{Name: " Client "})
	require.NoError(t, err)
	other, err := service.SaveTenant(ctx, 1, Tenant{Name: "Other"})
	require.NoError(t, err)
	require.NoError(t, service.DB.AutoMigrate(&vpnEnrollment{}, &vpnManagedSite{}))
	config := vpnConfigForTest(t, map[string]string{"92dfd7e1-2e7a-4791-8445-126425cbb4a0": "10.253.17.10"})
	config.managed = &vpnManagedCCD{dir: t.TempDir(), subnet: netip.MustParsePrefix("10.253.17.0/24")}
	for _, address := range []string{"10.253.17.0", "10.253.17.1", "10.253.17.255", "10.253.18.12"} {
		_, err := service.createVPNManagedSite(ctx, config, 1, vpnManagedSiteRequest{TenantID: tenant.ID, TunnelAddress: address})
		require.ErrorIs(t, err, errVPNTunnelAddress)
	}
	_, err = service.createVPNManagedSite(ctx, config, 1, vpnManagedSiteRequest{TenantID: tenant.ID, TunnelAddress: "10.253.17.10"})
	require.ErrorIs(t, err, errVPNAddressInUse)
	input := vpnManagedSiteRequest{TenantID: tenant.ID, TunnelAddress: "10.253.17.12", Notes: "Test node"}
	site, err := service.createVPNManagedSite(ctx, config, 1, input)
	require.NoError(t, err)
	require.Equal(t, "Client", site.Name)
	_, err = service.createVPNManagedSite(ctx, config, 1, vpnManagedSiteRequest{TenantID: other.ID, TunnelAddress: input.TunnelAddress})
	require.ErrorIs(t, err, errVPNAddressInUse)
	_, err = service.createVPNManagedSite(ctx, config, 1, vpnManagedSiteRequest{TenantID: tenant.ID, TunnelAddress: "10.253.17.13"})
	require.ErrorIs(t, err, errCustomerVPNConfigured)
	status, err := service.vpnStatus(ctx, config, site.ID)
	require.NoError(t, err)
	require.True(t, status.Available)
	require.False(t, status.Enrolled)

	code, err := service.issueVPNCode(ctx, config, 1, site.ID)
	require.NoError(t, err)
	secret, encodedName, hasName := strings.Cut(code.Code, ".")
	require.True(t, hasName)
	name, err := base64.RawURLEncoding.DecodeString(encodedName)
	require.NoError(t, err)
	require.Equal(t, tenant.Name, string(name))
	path := filepath.Join(config.managed.dir, site.ID)
	profile, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "# gva-managed-vpn-site\nifconfig-push 10.253.17.12 255.255.255.0\n", string(profile))
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	csr := testVPNCSR(t, key)
	_, err = service.enrollVPN(ctx, config, secret, site.ID, csr)
	require.ErrorIs(t, err, ErrDenied)
	_, err = service.enrollVPN(ctx, config, secret+".YW5vdGhlcg", site.ID, csr)
	require.ErrorIs(t, err, ErrDenied)
	credential, err := service.enrollVPN(ctx, config, code.Code, site.ID, csr)
	require.NoError(t, err)
	require.Equal(t, site.TunnelAddress, credential.TunnelAddress)
	require.Equal(t, tenant.Name, credential.CustomerName)
	_, err = service.enrollVPN(ctx, config, code.Code, site.ID, csr)
	require.ErrorIs(t, err, ErrDenied)
	require.NoError(t, os.Remove(path))
	renewed, err := service.renewVPN(ctx, config, credential.RenewalToken, csr)
	require.NoError(t, err)
	require.Equal(t, site.TunnelAddress, renewed.TunnelAddress)
	require.Equal(t, tenant.Name, renewed.CustomerName)
	require.FileExists(t, path)
}

func TestVPNManagedSiteDeletionRevokesCredentialsAndReleasesAddress(t *testing.T) {
	ctx := context.Background()
	service := openService(t)
	require.NoError(t, service.DB.AutoMigrate(&vpnEnrollment{}, &vpnManagedSite{}))
	dir, err := os.MkdirTemp("", "vpn-delete-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	config := vpnConfigForTest(t, nil)
	config.managed = &vpnManagedCCD{dir: dir, subnet: netip.MustParsePrefix("10.253.17.0/24")}
	hub := &vpnHub{dir: dir}
	tenant, err := service.SaveTenant(ctx, 1, Tenant{Name: "Connected site"})
	require.NoError(t, err)
	input := vpnManagedSiteRequest{TenantID: tenant.ID, TunnelAddress: "10.253.17.12"}
	site, err := service.createVPNManagedSite(ctx, config, 1, input)
	require.NoError(t, err)
	code, err := service.issueVPNCode(ctx, config, 1, site.ID)
	require.NoError(t, err)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	csr := testVPNCSR(t, key)
	profile, err := service.enrollVPN(ctx, config, code.Code, site.ID, csr)
	require.NoError(t, err)
	pending, err := service.issueVPNCode(ctx, config, 1, site.ID)
	require.NoError(t, err)

	require.ErrorIs(t, service.removeVPNHubSite(ctx, config, hub, 1, site.ID), errVPNHubUnavailable)
	require.FileExists(t, filepath.Join(dir, site.ID))
	view, err := service.vpnStatus(ctx, config, site.ID)
	require.NoError(t, err)
	require.True(t, view.Enrolled)

	listener, err := net.Listen("unix", filepath.Join(dir, "management.sock"))
	require.NoError(t, err)
	defer listener.Close()
	command := make(chan string, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		scanner := bufio.NewScanner(conn)
		if scanner.Scan() && scanner.Text() == "status 3" {
			_, _ = fmt.Fprintf(conn, "HEADER\tCLIENT_LIST\tCommon Name\tClient ID\tConnected Since (time_t)\tBytes Received\tBytes Sent\nCLIENT_LIST\t%s\t17\t1700000000\t6\t9\nEND\n", site.ID)
		}
		if scanner.Scan() {
			command <- scanner.Text()
			_, _ = fmt.Fprintln(conn, "SUCCESS: client killed")
		}
	}()
	require.NoError(t, service.removeVPNHubSite(ctx, config, hub, 1, site.ID))
	require.Equal(t, "client-kill 17", <-command)
	require.NoFileExists(t, filepath.Join(dir, site.ID))
	_, err = service.enrollVPN(ctx, config, pending.Code, site.ID, csr)
	require.ErrorIs(t, err, ErrDenied)
	_, err = service.renewVPN(ctx, config, profile.RenewalToken, csr)
	require.ErrorIs(t, err, ErrDenied)
	next, err := service.createVPNManagedSite(ctx, config, 1, input)
	require.NoError(t, err)
	require.NotEqual(t, site.ID, next.ID)
}

func TestVPNUnlinkPreservesBusinessSiteAndDisablesStaticCCD(t *testing.T) {
	ctx := context.Background()
	service := openService(t)
	require.NoError(t, service.DB.AutoMigrate(&vpnEnrollment{}, &vpnManagedSite{}))
	site := newSite(t, service, strings.Repeat("a", 64), strings.Repeat("b", 64))
	const address = "10.253.17.11"
	config := vpnConfigForTest(t, map[string]string{site.ID: address})
	dir, err := os.MkdirTemp("", "vpn-unlink-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	config.managed = &vpnManagedCCD{dir: dir, subnet: netip.MustParsePrefix("10.253.17.0/24")}
	path := filepath.Join(dir, site.ID)
	original := []byte("ifconfig-push 10.253.17.11 255.255.255.0\n")
	require.NoError(t, os.WriteFile(path, original, 0640))
	code, err := service.issueVPNCode(ctx, config, 1, site.ID)
	require.NoError(t, err)
	hub := &vpnHub{dir: dir}
	require.ErrorIs(t, service.removeVPNHubSite(ctx, config, hub, 1, site.ID), errVPNHubUnavailable)
	reverted, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, reverted)

	listener, err := net.Listen("unix", filepath.Join(dir, "management.sock"))
	require.NoError(t, err)
	defer listener.Close()
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		line, _ := bufio.NewReader(conn).ReadString('\n')
		if line == "status 3\n" {
			_, _ = fmt.Fprint(conn, "HEADER\tCLIENT_LIST\tCommon Name\nEND\n")
		}
	}()
	require.NoError(t, service.removeVPNHubSite(ctx, config, hub, 1, site.ID))
	require.NoError(t, service.DB.First(&Site{}, "id = ?", site.ID).Error)
	contents, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, disabledStaticCCD, string(contents))
	active, err := config.activeStaticSites()
	require.NoError(t, err)
	require.Empty(t, active)
	_, err = service.issueVPNCode(ctx, config, 1, site.ID)
	require.ErrorIs(t, err, ErrUnavailable)
	_, err = service.enrollVPN(ctx, config, code.Code, site.ID, "")
	require.ErrorIs(t, err, ErrDenied)
	replacement, err := service.createVPNManagedSite(ctx, config, 1, vpnManagedSiteRequest{TenantID: site.TenantID, TunnelAddress: address})
	require.NoError(t, err)
	require.NotEqual(t, site.ID, replacement.ID)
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
	api := API{service: service, vpn: cfg, admins: operatorPolicy{users: map[uint]bool{operator.ID: true}}}
	engine := gin.New()
	asUser := func(c *gin.Context) {
		id := operator.ID
		if c.GetHeader("X-Test-Role") == "viewer" {
			id++
		}
		c.Set("claims", &request.CustomClaims{BaseClaims: request.BaseClaims{ID: id, AuthorityId: operator.authorityID}, SessionID: operator.SessionID})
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
	legacy, _, _ := strings.Cut(pair.Code, ".")
	require.NoError(t, service.DB.Model(&vpnEnrollment{}).Where("site_id = ?", site.ID).
		Update("code_digest", credentialDigest(legacy)).Error)
	var profile vpnProfile
	require.Zero(t, post("/site-vpn/enroll", "", map[string]string{"code": legacy, "csrPem": csr}, &profile))
	require.Equal(t, site.ID, profile.SiteID)
	require.NotEmpty(t, profile.CustomerName)
	require.NotEmpty(t, profile.RenewalToken)
	renew := map[string]string{"renewalToken": profile.RenewalToken, "csrPem": csr}
	require.Zero(t, post("/site-vpn/renew", "", renew, nil))
	require.NoError(t, service.DB.Model(&vpnEnrollment{}).Where("site_id = ?", site.ID).
		Update("expires_at", time.Now().Add(-time.Minute)).Error)
	require.NotZero(t, post("/site-vpn/renew", "", renew, nil))
}
