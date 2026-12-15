package sitecontrol

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var errVPNHubUnavailable = errors.New("VPN 服务暂不可用")

type vpnHub struct {
	dir string
	mu  sync.Mutex // OpenVPN allows one management connection at a time.
}

type vpnHubSettings struct {
	Ping    int `json:"ping"`
	Timeout int `json:"timeout"`
	Verb    int `json:"verb"`
}

type vpnHubConfig struct {
	vpnHubSettings
	Revision string `json:"revision"`
	File     string `json:"file"`
}

type vpnHubClient struct {
	Session        string    `json:"session"`
	Name           string    `json:"name"`
	RealAddress    string    `json:"realAddress"`
	VirtualAddress string    `json:"virtualAddress"`
	ConnectedAt    time.Time `json:"connectedAt"`
	Received       uint64    `json:"received"`
	Sent           uint64    `json:"sent"`
	id             uint64
}

type vpnHubEnrollment struct {
	RemoteHost    string            `json:"remoteHost"`
	RemotePort    int               `json:"remotePort"`
	Protocol      string            `json:"protocol"`
	SiteIDs       []string          `json:"siteIds"`
	SiteAddresses map[string]string `json:"siteAddresses"`
	ManagedSubnet string            `json:"managedSubnet,omitempty"`
	ManagedPool   string            `json:"managedPool,omitempty"`
	ManagedSites  []vpnManagedSite  `json:"managedSites,omitempty"`
}

type vpnHubOverview struct {
	Enrollment *vpnHubEnrollment    `json:"enrollment,omitempty"`
	Connection *vpnServerConnection `json:"connection,omitempty"`
	Enabled    bool                 `json:"enabled"`
	Config     vpnHubConfig         `json:"config"`
	Clients    []vpnHubClient       `json:"clients"`
}

func (s vpnHubSettings) valid() bool {
	return s.Ping >= 1 && s.Ping <= 120 && s.Timeout >= 2*s.Ping && s.Timeout <= 600 && s.Verb >= 0 && s.Verb <= 6
}

func (s vpnHubSettings) render() []byte {
	return []byte(fmt.Sprintf("keepalive %d %d\nverb %d\n", s.Ping, s.Timeout, s.Verb))
}

func vpnDigest(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func (h *vpnHub) config() (vpnHubConfig, error) {
	raw, err := os.ReadFile(filepath.Join(h.dir, "settings.conf"))
	if err != nil {
		return vpnHubConfig{}, errVPNHubUnavailable
	}
	var settings vpnHubSettings
	count, _ := fmt.Sscanf(string(raw), "keepalive %d %d\nverb %d\n", &settings.Ping, &settings.Timeout, &settings.Verb)
	if count != 3 || !settings.valid() || !bytes.Equal(raw, settings.render()) {
		return vpnHubConfig{}, errVPNHubUnavailable
	}
	return vpnHubConfig{vpnHubSettings: settings, Revision: vpnDigest(raw), File: string(raw)}, nil
}

func (h *vpnHub) write(raw []byte) error {
	temp, err := os.CreateTemp(h.dir, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if err = temp.Chmod(0640); err == nil {
		_, err = temp.Write(raw)
	}
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temp.Name(), filepath.Join(h.dir, "settings.conf"))
}

type vpnManagement struct {
	net.Conn
	scan *bufio.Scanner
}

func (h *vpnHub) connect(ctx context.Context) (vpnManagement, error) {
	deadline := time.Now().Add(4 * time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	conn, err := (&net.Dialer{Deadline: deadline}).DialContext(ctx, "unix", filepath.Join(h.dir, "management.sock"))
	if err != nil {
		return vpnManagement{}, errVPNHubUnavailable
	}
	if err = conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return vpnManagement{}, errVPNHubUnavailable
	}
	return vpnManagement{Conn: conn, scan: bufio.NewScanner(conn)}, nil
}

func (m vpnManagement) command(command string) error {
	if _, err := fmt.Fprintln(m.Conn, command); err != nil {
		return errVPNHubUnavailable
	}
	for m.scan.Scan() {
		line := m.scan.Text()
		if strings.HasPrefix(line, "SUCCESS:") {
			return nil
		}
		if strings.HasPrefix(line, "ERROR:") {
			return ErrConflict
		}
	}
	return errVPNHubUnavailable
}

func (m vpnManagement) clients() ([]vpnHubClient, error) {
	if _, err := fmt.Fprintln(m.Conn, "status 3"); err != nil {
		return nil, errVPNHubUnavailable
	}
	clients := []vpnHubClient{}
	var fields map[string]int
	for m.scan.Scan() {
		line := m.scan.Text()
		if line == "END" && fields != nil {
			return clients, nil
		}
		parts := strings.Split(line, "\t")
		kind := parts[0]
		if kind == "HEADER" && len(parts) > 2 && parts[1] == "CLIENT_LIST" {
			fields = make(map[string]int, len(parts))
			for index, label := range parts[2:] {
				fields[label] = index + 1
			}
		}
		if kind != "CLIENT_LIST" {
			continue
		}
		value := func(label string) string {
			index := fields[label]
			if index == 0 || index >= len(parts) {
				return ""
			}
			return parts[index]
		}
		id, idErr := strconv.ParseUint(value("Client ID"), 10, 64)
		since, sinceErr := strconv.ParseInt(value("Connected Since (time_t)"), 10, 64)
		received, rxErr := strconv.ParseUint(value("Bytes Received"), 10, 64)
		sent, txErr := strconv.ParseUint(value("Bytes Sent"), 10, 64)
		if idErr != nil || sinceErr != nil || rxErr != nil || txErr != nil || len(clients) >= 5000 {
			return nil, errVPNHubUnavailable
		}
		name, real := value("Common Name"), value("Real Address")
		key := vpnDigest([]byte(fmt.Sprintf("%d\n%d\n%s\n%s", id, since, name, real)))
		clients = append(clients, vpnHubClient{Session: key, Name: name, RealAddress: real, VirtualAddress: value("Virtual Address"),
			ConnectedAt: time.Unix(since, 0).UTC(), Received: received, Sent: sent, id: id})
	}
	return nil, errVPNHubUnavailable
}

func (h *vpnHub) overview(ctx context.Context) (vpnHubOverview, error) {
	if h == nil {
		return vpnHubOverview{}, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	cfg, err := h.config()
	if err != nil {
		return vpnHubOverview{}, err
	}
	m, err := h.connect(ctx)
	if err != nil {
		return vpnHubOverview{}, err
	}
	defer m.Close()
	clients, err := m.clients()
	return vpnHubOverview{Enabled: true, Config: cfg, Clients: clients}, err
}

func (h *vpnHub) save(ctx context.Context, revision string, settings vpnHubSettings) (vpnHubConfig, error) {
	if h == nil {
		return vpnHubConfig{}, ErrDenied
	}
	if !settings.valid() {
		return vpnHubConfig{}, ErrInvalid
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	prev, err := h.config()
	if err != nil {
		return vpnHubConfig{}, err
	}
	if prev.Revision != revision {
		return vpnHubConfig{}, ErrConflict
	}
	if prev.vpnHubSettings == settings {
		return prev, nil
	}
	m, err := h.connect(ctx)
	if err != nil {
		return vpnHubConfig{}, err
	}
	defer m.Close()
	raw := settings.render()
	if err = h.write(raw); err != nil {
		return vpnHubConfig{}, err
	}
	if err = m.command("signal SIGHUP"); err != nil {
		return vpnHubConfig{}, errors.Join(err, h.write([]byte(prev.File)))
	}
	return vpnHubConfig{vpnHubSettings: settings, Revision: vpnDigest(raw), File: string(raw)}, nil
}

func (h *vpnHub) disconnect(ctx context.Context, session string) (vpnHubClient, error) {
	if h == nil {
		return vpnHubClient{}, ErrDenied
	}
	if len(session) != sha256.Size*2 {
		return vpnHubClient{}, ErrInvalid
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	m, err := h.connect(ctx)
	if err != nil {
		return vpnHubClient{}, err
	}
	defer m.Close()
	clients, err := m.clients()
	if err != nil {
		return vpnHubClient{}, err
	}
	for _, client := range clients {
		if client.Session == session {
			return client, m.command("client-kill " + strconv.FormatUint(client.id, 10))
		}
	}
	return vpnHubClient{}, ErrConflict
}

func (h *vpnHub) disconnectSite(ctx context.Context, siteID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, err := h.connect(ctx)
	if err != nil {
		return err
	}
	defer m.Close()
	clients, err := m.clients()
	if err != nil {
		return err
	}
	for _, client := range clients {
		if client.Name == siteID {
			err := m.command("client-kill " + strconv.FormatUint(client.id, 10))
			if errors.Is(err, ErrConflict) {
				// A client may have disconnected between status and client-kill.
				current, statusErr := m.clients()
				if statusErr != nil {
					return statusErr
				}
				if slices.ContainsFunc(current, func(c vpnHubClient) bool { return c.id == client.id }) {
					return err
				}
			} else if err != nil {
				return err
			}
		}
	}
	return nil
}
