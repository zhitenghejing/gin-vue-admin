package sitecontrol

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func (g *callGateway) provider() string {
	if g == nil {
		return ""
	}
	return g.Provider
}

func (g *callGateway) initLiveClient() error {
	for _, field := range []string{g.EntID, g.PassID, g.CallerID} {
		if strings.TrimSpace(field) == "" || len(field) > 256 {
			return ErrInvalid
		}
	}
	return g.initTransport()
}

func (g *callGateway) initTransport() error {
	endpoint, err := url.Parse(g.Endpoint)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
		return ErrInvalid
	}
	if endpoint.Scheme != "https" && !(g.AllowHTTP && g.Endpoint == call123HTTP) {
		return ErrInvalid
	}
	// Never redirect or replay a dial request. Keep credentials and numbers out of logs.
	g.client = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return nil
}

func (g *callGateway) sendRound(ctx context.Context, c callRequest) string {
	if !receiptID.MatchString(c.CSID) || g.CallbackURL == "" {
		return "unknown"
	}
	content := strings.TrimSpace(g.TTSContent)
	if content == "" {
		content = "warn"
	}
	body, err := json.Marshal(map[string]string{
		"entid": g.EntID, "passid": g.PassID, "callid": g.CallerID, "dst": c.Phone,
		"ttscontent": content, "csid": c.CSID, "callback": g.CallbackURL,
	})
	if err != nil {
		return "unknown"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.Endpoint, bytes.NewReader(body))
	if err != nil {
		return "unknown"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	res, err := g.client.Do(req)
	if err != nil {
		return "unknown"
	}
	defer res.Body.Close()
	return "HTTP " + strconv.Itoa(res.StatusCode)
}

// Editable endpoints are public HTTPS only. Check the actual connection IP
// after DNS resolution, not just the hostname at the time a policy is saved.
func publicIP(addr netip.Addr) bool {
	ip := addr.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!netip.MustParsePrefix("100.64.0.0/10").Contains(ip) &&
		!netip.MustParsePrefix("198.18.0.0/15").Contains(ip) &&
		!netip.MustParsePrefix("64:ff9b::/96").Contains(ip) &&
		ip.String() != "168.63.129.16"
}

func publicEndpoint(raw string) bool {
	u, err := canonicalHTTPS(raw)
	if err != nil || len(raw) > 1024 || u.Hostname() == "localhost" || strings.HasSuffix(u.Hostname(), ".localhost") || !strings.ContainsAny(u.Hostname(), ".:") {
		return false
	}
	if ip, e := netip.ParseAddr(u.Hostname()); e == nil {
		return publicIP(ip)
	}
	return true
}

func checkPublicIP(network, address string, c syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	ip, e := netip.ParseAddr(host)
	if err != nil || e != nil || !publicIP(ip) {
		return ErrDenied
	}
	return nil
}
