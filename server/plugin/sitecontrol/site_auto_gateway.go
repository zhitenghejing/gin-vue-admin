package sitecontrol

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitegateway"
	"github.com/flipped-aurora/gin-vue-admin/server/service/system"
	"go.uber.org/zap"
)

// Browser aliases do not change the DNS identity pinned by the paired connector.
type browserSite struct {
	Label       string `json:"label"`
	ConsoleAuth bool   `json:"consoleAuth,omitempty"`
}

type automationConfig struct {
	BrowserSites map[string]browserSite `json:"browserSites,omitempty"`
	// Only a Nightingale process colocated with the issuer can use a loopback backchannel.
	OIDCLoopbackByOrigin map[string]string `json:"oidcLoopbackByOrigin,omitempty"`
	PublicDomain         string            `json:"publicDomain"`
	PublicPort           uint16            `json:"publicPort,omitempty"`
	GatewayListen        string            `json:"gatewayListen"`
	ControlOrigin        string            `json:"controlOrigin"`
	GatewayControlOrigin string            `json:"gatewayControlOrigin"`
	IngressPort          int               `json:"ingressPort"`
	OIDCRootCAFile       string            `json:"oidcRootCaFile,omitempty"`
	VPNSocket            string            `json:"vpnSocket,omitempty"`
	BridgeControlPort    int               `json:"bridgeControlPort,omitempty"`
	BridgeIssuerPort     int               `json:"bridgeIssuerPort,omitempty"`
}

type gatewayManager struct {
	service    Service
	acr        string
	consoleACR string
	reload     sync.Mutex
	mu         sync.RWMutex
	byHost     map[string]*managedGateway
}

type managedGateway struct {
	keyHash, fingerprint, siteID, tenantID string
	until                                  time.Time
	server                                 *sitegateway.Gateway
	cancel                                 context.CancelFunc
	channels                               map[string]ChannelPeer
}

// ChannelPeer is consumed only by the scoped mobile and notification client.
type ChannelPeer struct {
	Origin url.URL      `json:"-"`
	Client *http.Client `json:"-"`
	Key    []byte       `json:"-"`
}

func newGatewayManager(service Service, acr string) *gatewayManager {
	return &gatewayManager{service: service, acr: acr}
}

func (m *gatewayManager) lookup(host string) *managedGateway {
	m.mu.RLock()
	defer m.mu.RUnlock()
	route := m.byHost[strings.ToLower(host)]
	if route == nil || !time.Now().Before(route.until) {
		return nil
	}
	return route
}

func (m *gatewayManager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route := m.lookup(r.Host)
	if route == nil {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}
	route.server.ServeHTTP(w, r)
}

func (m *gatewayManager) channel(site Site, channel string) (ChannelPeer, bool) {
	route := m.lookup(strings.TrimPrefix(m.service.automation.browserOrigin(site), "https://"))
	if route == nil || route.siteID != site.ID || route.tenantID != site.TenantID || route.fingerprint != site.GatewayFingerprint {
		return ChannelPeer{}, false
	}
	if !(channel == Mobile && site.MobileEnabled || channel == Notify && site.NotifyEnabled) {
		return ChannelPeer{}, false
	}
	p, ok := route.channels[channel]
	return p, ok
}

func (m *gatewayManager) replace(next map[string]*managedGateway) {
	m.mu.Lock()
	previous := m.byHost
	m.byHost = next
	m.mu.Unlock()
	for host, prior := range previous {
		current := next[host]
		if current == prior {
			continue
		}
		prior.cancel()
		if current == nil || prior.server != current.server {
			prior.server.CloseIdleConnections()
		}
		for _, p := range prior.channels {
			p.Client.CloseIdleConnections()
		}
	}
}

func (m *gatewayManager) close() {
	m.reload.Lock()
	defer m.reload.Unlock()
	m.replace(nil)
}

// Read only active, tenant-matched bindings. Encrypted material and OIDC
// metadata are loaded only for new or rotated gateways.
func (m *gatewayManager) refresh(ctx context.Context) error {
	m.reload.Lock()
	defer m.reload.Unlock()
	var sites []Site
	db := m.service.DB.WithContext(ctx)
	err := db.Model(&Site{}).Select("site_control_sites.id, site_control_sites.tenant_id, site_control_sites.remote_origin, site_control_sites.gateway_fingerprint").
		Joins("JOIN site_control_installations i ON i.site_id = site_control_sites.id").
		Joins("JOIN site_control_vpn_managed_sites v ON v.id = i.vpn_id AND v.tenant_id = site_control_sites.tenant_id AND v.tunnel_address = i.address").
		Joins("JOIN site_control_oidc o ON o.site_id = site_control_sites.id AND o.origin = site_control_sites.remote_origin").
		Where("i.expires_at > ? AND o.ready = ?", time.Now().UTC(), true).Find(&sites).Error
	if err != nil {
		return err
	}
	next := make(map[string]*managedGateway, len(sites))
	var failed int
	for _, site := range sites {
		host := strings.TrimPrefix(site.RemoteOrigin, "https://")
		if !idOK(site.ID) || host != m.service.automation.gatewayHost(site.ID) {
			failed++
			continue
		}
		host = strings.TrimPrefix(m.service.automation.browserOrigin(site), "https://")
		prior := m.lookup(host)
		if prior != nil && prior.fingerprint == site.GatewayFingerprint && prior.tenantID == site.TenantID {
			next[host] = prior
			continue
		}
		route, err := m.build(ctx, site, prior)
		if err != nil {
			failed++
			zap.L().Warn("site gateway not ready, retrying", zap.String("site", site.ID))
			continue
		}
		next[host] = route
	}
	m.replace(next)
	if failed > 0 {
		return fmt.Errorf("%d site gateways unavailable", failed)
	}
	return nil
}

func (m *gatewayManager) build(ctx context.Context, site Site, prior *managedGateway) (*managedGateway, error) {
	a := m.service.automation
	db := m.service.DB.WithContext(ctx)
	var row siteInstallation
	if err := db.First(&row, "site_id = ?", site.ID).Error; err != nil {
		return nil, err
	}
	ip, err := netip.ParseAddr(row.Address)
	if err != nil || !ip.IsPrivate() || !ip.Is4() || !a.vpn.managed.canAllocate(ip) || !time.Now().Before(row.ExpiresAt) {
		return nil, ErrDenied
	}
	var oidc siteOIDC
	if err = db.First(&oidc, "site_id = ? AND origin = ? AND ready = ?", site.ID, site.RemoteOrigin, true).Error; err != nil {
		return nil, err
	}
	runtime, err := (&system.IdentityService{}).Runtime()
	if err != nil {
		return nil, err
	}
	var material gatewayMaterial
	if err = runtime.OpenSiteGateway(row.binding(), row.Sealed, &material); err != nil {
		return nil, err
	}
	secret, err := runtime.OpenSiteClientSecret(oidc.gatewayID(), oidc.GatewaySecret)
	if err != nil {
		return nil, err
	}
	makeTunnel := func(cert, key string) sitegateway.Peer {
		return sitegateway.Peer{Origin: "https://" + net.JoinHostPort(row.Address, strconv.Itoa(a.settings.IngressPort)), DialContext: a.dial,
			Material: &sitegateway.Credentials{RootCA: []byte(material.IngressCA), Certificate: []byte(cert), Key: []byte(key)}}
	}
	control := sitegateway.Peer{Origin: a.settings.GatewayControlOrigin, Material: &sitegateway.Credentials{RootCA: []byte(certPEM(a.issuer.ca.Raw)), Certificate: []byte(material.ControlCert), Key: []byte(material.ControlKey)}}
	night := makeTunnel(material.TunnelCert, material.TunnelKey)
	route := &managedGateway{keyHash: row.KeyHash, siteID: site.ID, tenantID: site.TenantID, fingerprint: site.GatewayFingerprint, until: row.ExpiresAt, channels: make(map[string]ChannelPeer)}
	for channel, data := range map[string][3]string{Mobile: {material.MobileCert, material.MobileTLSKey, material.MobileKey}, Notify: {material.NotifyCert, material.NotifyTLSKey, material.NotifyKey}} {
		peer := makeTunnel(data[0], data[1])
		client, err := peer.Client()
		if err != nil {
			return nil, err
		}
		key, err := base64.RawURLEncoding.DecodeString(data[2])
		if err != nil || len(key) != 32 {
			return nil, ErrInvalid
		}
		endpoint, err := url.Parse(peer.Origin)
		if err != nil {
			return nil, ErrInvalid
		}
		route.channels[channel] = ChannelPeer{Origin: *endpoint, Client: client, Key: key}
	}
	if prior != nil && prior.keyHash == row.KeyHash {
		if err = prior.server.RotatePeers(control, night); err != nil {
			return nil, err
		}
		route.server = prior.server
	} else {
		acr := m.acr
		if a.settings.BrowserSites[site.ID].ConsoleAuth {
			acr = m.consoleACR
		}
		route.server, err = sitegateway.New(ctx, sitegateway.Config{SiteID: site.ID, Origin: a.browserOrigin(site), NightingaleOrigin: site.RemoteOrigin, Issuer: m.service.Issuer,
			OIDCRootCAFile: a.settings.OIDCRootCAFile, OIDCProxyURL: os.Getenv("GVA_IDENTITY_HTTP_PROXY"),
			ClientID: oidc.gatewayID(), ClientSecret: secret, RequiredACR: acr, MaxMFAAge: 600, SigningKey: material.SigningKey, Control: control, Nightingale: night})
		if err != nil {
			return nil, err
		}
	}
	health, cancel := context.WithCancel(ctx)
	route.cancel = cancel
	go route.server.ReportHealth(health)
	return route, nil
}
