package sitecontrol

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"net"
	"time"
)

// InstallationCSRs are optional on VPN-only enrollments. Never copy a CSR's
// requested subject, SANs or usages into a machine credential.
type InstallationCSRs struct {
	AgentCSRPEM   string `json:"agentCsrPem,omitempty"`
	IngressCSRPEM string `json:"ingressCsrPem,omitempty"`
}

type installationKeys struct {
	agent, ingress *ecdsa.PublicKey
	hash           string
}

func (req InstallationCSRs) keys(siteID, vpnHash string) (installationKeys, error) {
	agent, ah, err := vpnClientKey(req.AgentCSRPEM)
	if err != nil || ah == vpnHash {
		return installationKeys{}, ErrInvalid
	}
	ingress, ih, err := vpnClientKey(req.IngressCSRPEM)
	if err != nil || ih == vpnHash || ah == ih {
		return installationKeys{}, ErrInvalid
	}
	return installationKeys{agent: agent, ingress: ingress, hash: credentialDigest(siteID + vpnHash + ah + ih)}, nil
}

// Only this encrypted database object contains gateway private keys.
// The site gets two public certificates, never a CA or gateway private key.
type gatewayMaterial struct {
	IngressSigningKey                                  []byte
	AgentCert, IngressCA, IngressCert                  string
	SigningKey, MobileKey, NotifyKey                   string
	MobileCert, MobileTLSKey, NotifyCert, NotifyTLSKey string
	ControlCert, ControlKey, TunnelCert, TunnelKey     string
}

func certPEM(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func (i *siteCertificateIssuer) leaf(cn string, key *ecdsa.PublicKey, now, until time.Time, dns, ip string) (string, string, error) {
	tmpl := &x509.Certificate{
		Subject: pkix.Name{CommonName: cn}, NotBefore: now.Add(-5 * time.Minute), NotAfter: until,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	if tmpl.NotBefore.Before(i.ca.NotBefore) {
		tmpl.NotBefore = i.ca.NotBefore
	}
	if dns != "" {
		if net.ParseIP(ip).To4() == nil {
			return "", "", ErrInvalid
		}
		tmpl.DNSNames = []string{dns}
		tmpl.IPAddresses = []net.IP{net.ParseIP(ip)}
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, i.ca, key, i.key)
	if err != nil {
		return "", "", err
	}
	fp := sha256.Sum256(der)
	return certPEM(der), hex.EncodeToString(fp[:]), nil
}

func (i *siteCertificateIssuer) localClient(cn string, now, until time.Time) (cert, key, fp string, err error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", "", err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return "", "", "", err
	}
	cert, fp, err = i.leaf(cn, &k.PublicKey, now, until, "", "")
	if err != nil {
		return "", "", "", err
	}
	return cert, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})), fp, nil
}

func ingressAuthority(siteID, dns, ip string, now time.Time, previous gatewayMaterial, renewal bool) (*siteCertificateIssuer, error) {
	if previous.IngressCA != "" {
		block, _ := pem.Decode([]byte(previous.IngressCA))
		if block == nil {
			return nil, ErrUnavailable
		}
		ca, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !ca.IsCA || !ca.MaxPathLenZero || ca.Subject.CommonName != "ingress-"+siteID || len(ca.PermittedDNSDomains) != 1 || ca.PermittedDNSDomains[0] != dns || len(ca.PermittedIPRanges) != 1 || ca.PermittedIPRanges[0].String() != ip+"/32" {
			return nil, ErrUnavailable
		}
		key, err := x509.ParseECPrivateKey(previous.IngressSigningKey)
		if err != nil || !key.PublicKey.Equal(ca.PublicKey) {
			return nil, ErrUnavailable
		}
		if renewal || ca.NotAfter.Sub(now) > vpnCertLifetime {
			return &siteCertificateIssuer{ca: ca, key: key}, nil
		}
		// The last certificate period is the administrator's window
		// to re-pair, replace the root and update trusted LAN devices.
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		Subject: pkix.Name{CommonName: "ingress-" + siteID}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(5, 0, 0),
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: []string{dns}, ExcludedDNSDomains: []string{"." + dns},
		PermittedIPRanges: []*net.IPNet{{IP: net.ParseIP(ip).To4(), Mask: net.CIDRMask(32, 32)}},
		IsCA:              true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &siteCertificateIssuer{ca: ca, key: key}, nil
}

// Keep the constrained site trust root across leaf rotations. Only the
// sealed installation holds its signing key. Replacement starts a new root.
func (i *siteCertificateIssuer) issueAccess(site *Site, row *siteInstallation, keys installationKeys, now time.Time, previous gatewayMaterial, renewal bool) (gatewayMaterial, error) {
	var material gatewayMaterial
	until := row.ExpiresAt
	if now.Before(i.ca.NotBefore) || until.After(i.ca.NotAfter) || until.Sub(now) <= vpnRenewWindow {
		return material, ErrUnavailable
	}
	origin, err := canonicalHTTPS(site.RemoteOrigin)
	if err != nil {
		return material, err
	}
	// The browser origin may contain a port, but certificate DNS names cannot.
	dns := origin.Hostname()
	tunnel, err := ingressAuthority(site.ID, dns, row.Address, now, previous, renewal)
	if err != nil {
		return material, err
	}
	if until.After(tunnel.ca.NotAfter) {
		until = tunnel.ca.NotAfter
		row.ExpiresAt = until
	}
	if until.Sub(now) <= vpnRenewWindow {
		return material, ErrUnavailable
	}
	fp := sha256.Sum256(tunnel.ca.Raw)
	row.RootFingerprint = hex.EncodeToString(fp[:])
	row.RootExpiresAt = tunnel.ca.NotAfter
	material.IngressCA = certPEM(tunnel.ca.Raw)
	material.IngressSigningKey, err = x509.MarshalECPrivateKey(tunnel.key.(*ecdsa.PrivateKey))
	if err != nil {
		return material, err
	}
	material.AgentCert, site.AgentFingerprint, err = i.leaf("gva-agent-"+site.ID, keys.agent, now, until, "", "")
	if err != nil {
		return material, err
	}
	material.IngressCert, _, err = tunnel.leaf("n9e-"+site.ID, keys.ingress, now, until, dns, row.Address)
	if err != nil {
		return material, err
	}
	material.ControlCert, material.ControlKey, site.GatewayFingerprint, err = i.localClient("gva-gateway-"+site.ID, now, until)
	if err != nil {
		return material, err
	}
	material.TunnelCert, material.TunnelKey, _, err = tunnel.localClient("gva-ingress-"+site.ID, now, until)
	if err != nil {
		return material, err
	}
	material.MobileCert, material.MobileTLSKey, _, err = tunnel.localClient("gva-mobile-"+site.ID, now, until)
	if err != nil {
		return material, err
	}
	material.NotifyCert, material.NotifyTLSKey, _, err = tunnel.localClient("gva-notify-"+site.ID, now, until)
	if err != nil {
		return material, err
	}
	material.SigningKey, material.MobileKey, material.NotifyKey = previous.SigningKey, previous.MobileKey, previous.NotifyKey
	for _, key := range []*string{&material.SigningKey, &material.MobileKey, &material.NotifyKey} {
		if *key == "" {
			*key, err = credentialSecret()
			if err != nil {
				return material, err
			}
		}
	}
	return material, nil
}

func (i *siteCertificateIssuer) signedByCurrentCA(cert string) bool {
	block, _ := pem.Decode([]byte(cert))
	if block == nil {
		return false
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	return err == nil && leaf.CheckSignatureFrom(i.ca) == nil
}
