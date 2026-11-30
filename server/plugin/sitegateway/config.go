package sitegateway

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Peer configures a single TLS-authenticated server. The certificate and key
// identify this gateway separately to the control plane and to Nightingale.
type Peer struct {
	Origin          string `json:"origin"`
	RootCAFile      string `json:"rootCAFile"`
	CertificateFile string `json:"certificateFile"`
	KeyFile         string `json:"keyFile"`
}

type Config struct {
	SiteID         string `json:"siteId"`
	Origin         string `json:"origin"`
	Issuer         string `json:"issuer"`
	OIDCRootCAFile string `json:"oidcRootCAFile"`
	OIDCProxyURL   string `json:"oidcProxyUrl"`
	ClientID       string `json:"clientId"`
	ClientSecret   string `json:"clientSecret"`
	RequiredACR    string `json:"requiredACR"`
	MaxMFAAge      int    `json:"maxMFAAgeSeconds"`
	SigningKey     string `json:"signingKey"`
	Control        Peer   `json:"control"`
	Nightingale    Peer   `json:"nightingale"`
}

// New discovers the configured OIDC issuer and verifies all gateway inputs
// before the HTTP server binds. Each process serves exactly one site.
func New(ctx context.Context, config Config) (*Gateway, error) {
	origin, err := parseHTTPS(config.Origin, false)
	if err != nil {
		return nil, fmt.Errorf("gateway origin: %w", err)
	}
	issuer, err := parseHTTPS(config.Issuer, true)
	if err != nil || config.Issuer != issuer.String() || issuer.Path == "" {
		return nil, errors.New("issuer must be the exact HTTPS realm URL")
	}
	if !validIdentifier(config.SiteID) || config.ClientID == "" || config.ClientSecret == "" || config.RequiredACR == "" || config.MaxMFAAge < 60 || config.MaxMFAAge > 3600 {
		return nil, errors.New("site ID, confidential client, required ACR and MFA age (60–3600 seconds) are required")
	}
	signingKey, err := base64.RawURLEncoding.DecodeString(config.SigningKey)
	if err != nil || len(signingKey) < sha256.Size {
		return nil, errors.New("signingKey must be an unpadded base64url key of at least 32 bytes")
	}
	control, err := newPeer(config.Control)
	if err != nil {
		return nil, fmt.Errorf("control peer: %w", err)
	}
	night, err := newPeer(config.Nightingale)
	if err != nil {
		return nil, fmt.Errorf("Nightingale peer: %w", err)
	}
	oidcClient, err := newHTTPClient(config.OIDCRootCAFile, nil)
	if err != nil {
		return nil, fmt.Errorf("OIDC TLS: %w", err)
	}
	if config.OIDCProxyURL != "" {
		proxy, err := oidcProxy(config.OIDCProxyURL)
		if err != nil {
			return nil, err
		}
		oidcClient.Transport.(*http.Transport).Proxy = http.ProxyURL(proxy)
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, oidcClient), config.Issuer)
	if err != nil {
		return nil, errors.New("configured OIDC provider discovery failed")
	}
	endpoint := provider.Endpoint()
	for _, raw := range []string{endpoint.AuthURL, endpoint.TokenURL} {
		if !withinIssuer(issuer, raw) {
			return nil, errors.New("OIDC authentication and token endpoints must be under the configured issuer")
		}
	}
	var metadata struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if provider.Claims(&metadata) != nil || !withinIssuer(issuer, metadata.JWKSURI) {
		return nil, errors.New("OIDC JWKS endpoint must be under the configured issuer")
	}
	return &Gateway{
		origin: origin, issuer: issuer, siteID: config.SiteID, requiredACR: config.RequiredACR,
		maxAge: time.Duration(config.MaxMFAAge) * time.Second, signingKey: signingKey,
		clock: time.Now, control: control, night: night, oidcClient: oidcClient,
		oauth: oauth2.Config{
			ClientID: config.ClientID, ClientSecret: config.ClientSecret, Endpoint: endpoint,
			RedirectURL: origin.String() + "/access/callback", Scopes: []string{oidc.ScopeOpenID},
		},
		verify: provider.Verifier(&oidc.Config{ClientID: config.ClientID}).Verify,
		flows:  make(map[string]loginFlow), sessions: make(map[string]session),
	}, nil
}

func oidcProxy(raw string) (*url.URL, error) {
	proxy, err := url.Parse(raw)
	if err == nil && proxy.Scheme == "http" && proxy.Hostname() == "127.0.0.1" && proxy.User == nil && proxy.Path == "" &&
		proxy.RawQuery == "" && !proxy.ForceQuery && proxy.Fragment == "" {
		port, err := strconv.Atoi(proxy.Port())
		if err == nil && port >= 1024 && port <= 65535 {
			return proxy, nil
		}
	}
	return nil, errors.New("OIDC proxy must be an explicit loopback HTTP port")
}

func parseHTTPS(raw string, allowPath bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || (!allowPath && u.Path != "" && u.Path != "/") {
		return nil, errors.New("must be an explicit HTTPS origin or allowed realm URL")
	}
	u.Host = strings.ToLower(u.Host)
	if !allowPath {
		u.Path = ""
	}
	return u, nil
}

func withinIssuer(issuer *url.URL, raw string) bool {
	u, err := parseHTTPS(raw, true)
	return err == nil && issuer.Host == u.Host && strings.HasPrefix(u.Path, issuer.Path+"/")
}

type peerClient struct {
	origin *url.URL
	http   *http.Client
}

func newPeer(config Peer) (peerClient, error) {
	origin, err := parseHTTPS(config.Origin, false)
	if err != nil {
		return peerClient{}, err
	}
	credential, err := tls.LoadX509KeyPair(config.CertificateFile, config.KeyFile)
	if err != nil {
		return peerClient{}, errors.New("a usable client certificate and key are required")
	}
	client, err := newHTTPClient(config.RootCAFile, []tls.Certificate{credential})
	return peerClient{origin: origin, http: client}, err
}

func newHTTPClient(rootFile string, certs []tls.Certificate) (*http.Client, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: certs}
	if rootFile != "" {
		contents, err := os.ReadFile(rootFile)
		if err != nil {
			return nil, errors.New("cannot read TLS root CA")
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(contents) {
			return nil, errors.New("TLS root CA does not contain certificates")
		}
		config.RootCAs = roots
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = config
	return &http.Client{
		Transport: transport, Timeout: 12 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}
