// Package sitechannel sends scoped machine requests to the registered nightingale sites.
package sitechannel

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitecontrol"
)

type Endpoint struct {
	SiteID                string `json:"siteId"`
	Origin                string `json:"origin"`
	RootCAFile            string `json:"rootCAFile"`
	CertificateFile       string `json:"certificateFile"`
	KeyFile               string `json:"keyFile"`
	MobileKeyFile         string `json:"mobileKeyFile"`
	NotifyKeyFile         string `json:"notifyKeyFile"`
	NotifyCertificateFile string `json:"notifyCertificateFile"`
	NotifyTLSKeyFile      string `json:"notifyTLSKeyFile"`
}

type Client struct {
	peers   map[string]peer
	resolve func(sitecontrol.Site, string) (sitecontrol.ChannelPeer, bool)
}

type peer struct {
	origin  url.URL
	clients map[string]*http.Client
	keys    map[string][]byte
}

type ResponseError int

func (e ResponseError) Error() string { return "站点请求未完成" }
func (e ResponseError) Status() int   { return int(e) }

var mobilePath = regexp.MustCompile(`^/site/v17/machine/mobile/((alerts|targets)(/[1-9][0-9]{0,18})?|cmdb/(access|devices|catalog|rack-alerts)|archives/(inspection|training|incident)(/[1-9][0-9]{0,18})?)$`)
var mobileArchiveFile = regexp.MustCompile(`^/site/v17/machine/mobile/archives/(inspection|training|incident)/[1-9][0-9]{0,18}/files/[1-9][0-9]{0,18}$`)

const MaxArchiveFileBytes = 50 << 20

// ManagedOnly resolves dynamically paired sites without a static peers file.
func ManagedOnly() *Client { return &Client{resolve: sitecontrol.ManagedChannel} }

func Load(path string) (*Client, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 256<<10 {
		return nil, errors.New("微信站点配置需保存为私有 JSON 文件")
	}
	var endpoints []Endpoint
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&endpoints) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("微信站点配置 JSON 无效")
	}
	client := &Client{peers: make(map[string]peer, len(endpoints)), resolve: sitecontrol.ManagedChannel}
	for _, endpoint := range endpoints {
		if endpoint.SiteID == "" || client.peers[endpoint.SiteID].clients != nil {
			return nil, errors.New("微信站点标识缺失或重复")
		}
		value, err := openPeer(endpoint)
		if err != nil {
			return nil, err
		}
		client.peers[endpoint.SiteID] = value
	}
	return client, nil
}

func openPeer(endpoint Endpoint) (peer, error) {
	u, err := url.Parse(endpoint.Origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return peer{}, errors.New("夜莺机器入口需为固定 HTTPS origin")
	}
	ca, err := os.ReadFile(endpoint.RootCAFile)
	if err != nil {
		return peer{}, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return peer{}, errors.New("夜莺站点 CA 文件无效")
	}
	keys := make(map[string][]byte)
	clients := make(map[string]*http.Client)
	certificates := make(map[string][]byte)
	for channel, file := range map[string]string{sitecontrol.Mobile: endpoint.MobileKeyFile, sitecontrol.Notify: endpoint.NotifyKeyFile} {
		if file == "" {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			return peer{}, err
		}
		key, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || len(key) < sha256.Size {
			return peer{}, errors.New("站点渠道签名密钥无效")
		}
		keys[channel] = key
		certFile, tlsKeyFile := endpoint.CertificateFile, endpoint.KeyFile
		if channel == sitecontrol.Notify {
			certFile, tlsKeyFile = endpoint.NotifyCertificateFile, endpoint.NotifyTLSKeyFile
		}
		cert, err := tls.LoadX509KeyPair(certFile, tlsKeyFile)
		if err != nil {
			return peer{}, err
		}
		certificates[channel] = cert.Certificate[0]
		clients[channel] = &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}, Transport: &http.Transport{TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12, RootCAs: roots, Certificates: []tls.Certificate{cert},
		}}}
	}
	if len(keys) == 0 || bytes.Equal(keys[sitecontrol.Mobile], keys[sitecontrol.Notify]) ||
		bytes.Equal(certificates[sitecontrol.Mobile], certificates[sitecontrol.Notify]) {
		return peer{}, errors.New("站点渠道需使用独立签名密钥和客户端证书")
	}
	return peer{origin: *u, clients: clients, keys: keys}, nil
}

func (c *Client) Call(ctx context.Context, site sitecontrol.Site, grant sitecontrol.Grant, person sitecontrol.Person,
	method, path string, query url.Values, payload, output any) error {
	res, err := c.open(ctx, site, grant, person, method, path, query, payload, false)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	result, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if err != nil || len(result) > 1<<20 || json.Unmarshal(result, output) != nil {
		return ResponseError(http.StatusBadGateway)
	}
	return nil
}

// OpenArchiveFile opens an authorized, size-bounded mobile attachment response.
// The caller closes the body.
func (c *Client) OpenArchiveFile(ctx context.Context, site sitecontrol.Site, grant sitecontrol.Grant, person sitecontrol.Person,
	path string) (*http.Response, error) {
	res, err := c.open(ctx, site, grant, person, http.MethodGet, path, nil, nil, true)
	if err != nil {
		return nil, err
	}
	if res.ContentLength < 0 || res.ContentLength > MaxArchiveFileBytes {
		res.Body.Close()
		return nil, ResponseError(http.StatusBadGateway)
	}
	return res, nil
}

func (c *Client) open(ctx context.Context, site sitecontrol.Site, grant sitecontrol.Grant, person sitecontrol.Person,
	method, path string, query url.Values, payload any, file bool) (*http.Response, error) {
	if c == nil || site.ID == "" || site.ID != grant.SiteID || site.TenantID != grant.TenantID || person.ID != grant.PersonID ||
		person.Issuer == "" || person.Subject == "" || grant.ID == "" || grant.Version == 0 {
		return nil, ResponseError(http.StatusForbidden)
	}
	mobileGet := grant.Channel == sitecontrol.Mobile && method == http.MethodGet && payload == nil
	if file {
		if !mobileGet || !mobileArchiveFile.MatchString(path) {
			return nil, ResponseError(http.StatusForbidden)
		}
	} else if !(mobileGet && mobilePath.MatchString(path) ||
		(grant.Channel == sitecontrol.Notify && method == http.MethodPost && path == "/site/v17/machine/notify/eligibility" && len(query) == 0)) {
		return nil, ResponseError(http.StatusForbidden)
	}
	p, ok := c.peers[site.ID]
	if !ok && c.resolve != nil {
		var source sitecontrol.ChannelPeer
		source, ok = c.resolve(site, grant.Channel)
		if ok {
			p = peer{origin: source.Origin, clients: map[string]*http.Client{grant.Channel: source.Client}, keys: map[string][]byte{grant.Channel: source.Key}}
		}
	}
	if !ok || p.clients[grant.Channel] == nil || len(p.keys[grant.Channel]) < sha256.Size {
		return nil, ResponseError(http.StatusServiceUnavailable)
	}
	var body []byte
	var err error
	if payload != nil {
		body, err = json.Marshal(payload)
		if err != nil {
			return nil, err
		}
	}
	endpoint := p.origin
	endpoint.Path, endpoint.RawQuery = path, query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if err := sign(req, p.keys[grant.Channel], site, grant, person, body); err != nil {
		return nil, err
	}
	client := *p.clients[grant.Channel]
	if file {
		client.Timeout = 45 * time.Second
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, ResponseError(http.StatusServiceUnavailable)
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, ResponseError(res.StatusCode)
	}
	return res, nil
}

func sign(req *http.Request, key []byte, site sitecontrol.Site, grant sitecontrol.Grant, person sitecontrol.Person, body []byte) error {
	var random [24]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	nonce := base64.RawURLEncoding.EncodeToString(random[:])
	actor, err := json.Marshal(map[string]any{
		"siteId": site.ID, "tenantId": site.TenantID, "personId": person.ID, "grantId": grant.ID,
		"version": grant.Version, "channel": grant.Channel, "issuer": person.Issuer, "subject": person.Subject, "requestId": nonce,
	})
	if err != nil {
		return err
	}
	encoded := base64.RawURLEncoding.EncodeToString(actor)
	at := strconv.FormatInt(time.Now().Unix(), 10)
	sum := sha256.Sum256(body)
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), req.URL.RawQuery, hex.EncodeToString(sum[:]), encoded, at, nonce}, "\n")
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(canonical))
	req.Header.Set("X-V17-Actor", encoded)
	req.Header.Set("X-V17-Time", at)
	req.Header.Set("X-V17-Nonce", nonce)
	req.Header.Set("X-V17-Signature", base64.RawURLEncoding.EncodeToString(mac.Sum(nil)))
	return nil
}
