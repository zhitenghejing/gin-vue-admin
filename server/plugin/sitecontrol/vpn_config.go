package sitecontrol

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	vpnCodeLifetime = 10 * time.Minute
	vpnCertLifetime = 90 * 24 * time.Hour
	vpnRenewWindow  = 14 * 24 * time.Hour
)

type vpnFileConfig struct {
	RemoteHost      string            `json:"remoteHost"`
	RemotePort      int               `json:"remotePort"`
	Protocol        string            `json:"protocol"`
	ServerName      string            `json:"serverName"`
	CACertFile      string            `json:"caCertFile"`
	CAKeyFile       string            `json:"caKeyFile"`
	TLSCryptKeyFile string            `json:"tlsCryptKeyFile"`
	Sites           map[string]string `json:"sites"`
	ManagedSubnet   string            `json:"managedSubnet"`
	ManagedCCDDir   string            `json:"managedCCDDir"`
	ManagedPool     string            `json:"managedPool"`
}

type vpnConfig struct {
	vpnFileConfig
	ca      *x509.Certificate
	signer  crypto.Signer
	caPEM   string
	tlsKey  string
	managed *vpnManagedCCD
}

var vpnHostPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$`)

func vpnHostValid(value string) bool {
	if !vpnHostPattern.MatchString(value) {
		return false
	}
	for label := range strings.SplitSeq(value, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	return true
}

func loadVPNConfig(path string) (*vpnConfig, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read site VPN configuration: %w", err)
	}
	var input vpnFileConfig
	if err := json.Unmarshal(data, &input); err != nil {
		return nil, fmt.Errorf("parse site VPN configuration: %w", err)
	}
	if !vpnHostValid(input.RemoteHost) || !vpnHostValid(input.ServerName) ||
		input.RemotePort < 1 || input.RemotePort > 65535 || input.Protocol != "udp" && input.Protocol != "tcp" {
		return nil, errors.New("site VPN endpoint or server name is invalid")
	}
	addresses := make(map[netip.Addr]bool, len(input.Sites))
	for siteID, address := range input.Sites {
		ip, err := netip.ParseAddr(address)
		if !idOK(siteID) || siteID != strings.ToLower(siteID) || err != nil || !ip.Is4() || !ip.IsPrivate() || addresses[ip] {
			return nil, errors.New("site VPN requires unique private IPv4 addresses for registered site IDs")
		}
		addresses[ip] = true
	}

	caPEM, err := os.ReadFile(input.CACertFile)
	if err != nil {
		return nil, fmt.Errorf("read site VPN CA certificate: %w", err)
	}
	caBlock, rest := pem.Decode(caPEM)
	if caBlock == nil || caBlock.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("site VPN CA must contain one PEM certificate")
	}
	ca, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil || !ca.BasicConstraintsValid || !ca.IsCA || ca.KeyUsage&x509.KeyUsageCertSign == 0 ||
		time.Now().Before(ca.NotBefore) || time.Until(ca.NotAfter) <= vpnRenewWindow {
		return nil, errors.New("site VPN CA is not a currently usable signing certificate")
	}
	keyPEM, err := os.ReadFile(input.CAKeyFile)
	if err != nil {
		return nil, fmt.Errorf("read site VPN CA signing key: %w", err)
	}
	signer, err := vpnCASigner(keyPEM)
	if err != nil {
		return nil, err
	}
	publicKey, err := x509.MarshalPKIXPublicKey(signer.Public())
	if err != nil || !bytes.Equal(ca.RawSubjectPublicKeyInfo, publicKey) {
		return nil, errors.New("site VPN CA signing key does not match the certificate")
	}

	result := &vpnConfig{vpnFileConfig: input, ca: ca, signer: signer, caPEM: string(caPEM)}
	if input.ManagedSubnet != "" || input.ManagedCCDDir != "" || input.ManagedPool != "" {
		prefix, err := netip.ParsePrefix(input.ManagedSubnet)
		if err != nil || !prefix.Addr().Is4() || !prefix.Addr().IsPrivate() || prefix != prefix.Masked() ||
			prefix.Bits() < 16 || prefix.Bits() > 29 || !filepath.IsAbs(input.ManagedCCDDir) {
			return nil, errors.New("managed VPN sites require a canonical private IPv4 subnet and absolute CCD directory")
		}
		info, err := os.Stat(input.ManagedCCDDir)
		if err != nil || !info.IsDir() {
			return nil, errors.New("managed VPN CCD directory must exist")
		}
		managed := &vpnManagedCCD{dir: input.ManagedCCDDir, subnet: prefix}
		if input.ManagedPool != "" {
			pool, err := netip.ParsePrefix(input.ManagedPool)
			if err != nil || pool != pool.Masked() || pool.Bits() < prefix.Bits() || !prefix.Contains(pool.Addr()) ||
				(pool.Bits() == 32 && !managed.usable(pool.Addr())) ||
				(pool.Bits() == 31 && pool.Addr() == prefix.Addr()) {
				return nil, errors.New("managed VPN pool must be within the VPN subnet and contain usable addresses")
			}
			managed.pool = pool
		}
		for ip := range addresses {
			if !managed.usable(ip) {
				return nil, errors.New("static VPN site address is outside the managed address range")
			}
		}
		result.managed = managed
	}
	if input.TLSCryptKeyFile != "" {
		key, err := os.ReadFile(input.TLSCryptKeyFile)
		if err != nil {
			return nil, fmt.Errorf("read site VPN tls-crypt key: %w", err)
		}
		result.tlsKey, err = normalizeVPNStaticKey(string(key))
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func vpnCASigner(data []byte) (crypto.Signer, error) {
	key, rest := pem.Decode(data)
	if key == nil || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("site VPN CA signing key must be one unencrypted PEM private key")
	}
	var value any
	var err error
	switch key.Type {
	case "PRIVATE KEY":
		value, err = x509.ParsePKCS8PrivateKey(key.Bytes)
	case "EC PRIVATE KEY":
		value, err = x509.ParseECPrivateKey(key.Bytes)
	case "RSA PRIVATE KEY":
		value, err = x509.ParsePKCS1PrivateKey(key.Bytes)
	}
	signer, ok := value.(crypto.Signer)
	if err != nil || !ok {
		return nil, errors.New("site VPN CA signing key is not supported")
	}
	return signer, nil
}

func normalizeVPNStaticKey(raw string) (string, error) {
	const begin, end = "-----BEGIN OpenVPN Static key V1-----", "-----END OpenVPN Static key V1-----"
	inside := false
	var lines []string
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if inside {
			if line == end {
				var key strings.Builder
				for _, part := range lines {
					key.WriteString(part)
				}
				if data, err := hex.DecodeString(key.String()); err == nil && len(data) == 256 {
					return begin + "\n" + strings.Join(lines, "\n") + "\n" + end + "\n", nil
				}
				break
			}
			lines = append(lines, line)
		} else if line == begin {
			inside = true
		}
	}
	return "", errors.New("site VPN tls-crypt key is not an OpenVPN static key")
}

func (c *vpnConfig) signed(certificate string) bool {
	block, _ := pem.Decode([]byte(certificate))
	if block == nil {
		return false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	return err == nil && bytes.Equal(cert.RawIssuer, c.ca.RawSubject) && cert.CheckSignatureFrom(c.ca) == nil
}

type signedVPNCertificate struct {
	pem       string
	serial    string
	expiresAt time.Time
}

func (c *vpnConfig) sign(siteID string, publicKey crypto.PublicKey, now time.Time) (signedVPNCertificate, error) {
	expires := now.Add(vpnCertLifetime).Truncate(time.Second)
	if c.ca.NotAfter.Before(expires) {
		expires = c.ca.NotAfter
	}
	if now.Before(c.ca.NotBefore) || expires.Sub(now) <= vpnRenewWindow {
		return signedVPNCertificate{}, ErrUnavailable
	}
	one := big.NewInt(1)
	limit := new(big.Int).Lsh(one, 128)
	serial, err := rand.Int(rand.Reader, limit.Sub(limit, one))
	if err != nil {
		return signedVPNCertificate{}, err
	}
	serial.Add(serial, one)
	notBefore := now.Add(-time.Minute)
	if notBefore.Before(c.ca.NotBefore) {
		notBefore = c.ca.NotBefore
	}
	cert := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: siteID},
		NotBefore:    notBefore,
		NotAfter:     expires,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, c.ca, publicKey, c.signer)
	if err != nil {
		return signedVPNCertificate{}, err
	}
	return signedVPNCertificate{
		pem:    string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		serial: serial.Text(16), expiresAt: expires,
	}, nil
}
