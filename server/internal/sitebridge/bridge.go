// Package sitebridge connects a private OpenVPN network namespace to the
// control plane. It neither terminates TLS nor accepts a client-supplied port.
package sitebridge

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var errConfig = errors.New("invalid site VPN bridge configuration")

type endpoint struct {
	listen func() (net.Listener, error)
	handle func(context.Context, net.Conn)
}

func serve(ctx context.Context, endpoints ...endpoint) (func(), error) {
	ctx, cancel := context.WithCancel(ctx)
	var listeners []net.Listener
	var all sync.WaitGroup
	stop := sync.OnceFunc(func() {
		cancel()
		for _, ln := range listeners {
			_ = ln.Close()
		}
		all.Wait()
	})
	for _, ep := range endpoints {
		ln, err := ep.listen()
		if err != nil {
			stop()
			return nil, err
		}
		listeners = append(listeners, ln)
	}
	for i, ln := range listeners {
		slots := make(chan struct{}, 128)
		all.Go(func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				select {
				case slots <- struct{}{}:
					all.Go(func() {
						defer func() { <-slots }()
						defer conn.Close()
						stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
						defer stopClose()
						_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
						endpoints[i].handle(ctx, conn)
					})
				default:
					_ = conn.Close()
				}
			}
		})
	}
	context.AfterFunc(ctx, stop)
	return stop, nil
}

func privateSocket(dir, name string) func() (net.Listener, error) {
	return func() (net.Listener, error) {
		info, err := os.Lstat(dir)
		if err != nil || !filepath.IsAbs(dir) || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return nil, errConfig
		}
		path := filepath.Join(dir, name)
		if entry, err := os.Lstat(path); err == nil {
			if entry.Mode()&os.ModeSocket == 0 {
				return nil, errConfig
			}
			active, dialErr := net.DialTimeout("unix", path, time.Second)
			if dialErr == nil {
				_ = active.Close()
				return nil, errConfig
			}
			if !errors.Is(dialErr, syscall.ECONNREFUSED) {
				return nil, errConfig
			}
			if err := os.Remove(path); err != nil {
				return nil, err
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		ln, err := net.Listen("unix", path)
		if err != nil {
			return nil, err
		}
		if err = os.Chmod(path, 0600); err != nil {
			_ = ln.Close()
			return nil, err
		}
		return ln, nil
	}
}

// ListenAlerts accepts alerts from the VPN namespace on a private socket.
func ListenAlerts(path string) (net.Listener, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Base(path) != "alerts.sock" {
		return nil, errConfig
	}
	return privateSocket(filepath.Dir(path), "alerts.sock")()
}

func pipe(a, b net.Conn) {
	defer b.Close()
	until := time.Now().Add(10 * time.Minute)
	_ = a.SetDeadline(until)
	_ = b.SetDeadline(until)
	done := make(chan struct{})
	go func() { _, _ = io.Copy(b, a); _ = b.Close(); close(done) }()
	_, _ = io.Copy(a, b)
	_ = a.Close()
	<-done
}

var dialer = net.Dialer{Timeout: 5 * time.Second}

type Host struct {
	Dir, Control, Issuer, HTTPProxy string
}

func StartHost(ctx context.Context, cfg Host) (func(), error) {
	control, err := netip.ParseAddrPort(cfg.Control)
	if err != nil || control.Port() == 0 || !control.Addr().IsLoopback() && !control.Addr().IsPrivate() {
		return nil, errConfig
	}
	u, err := url.Parse(cfg.Issuer)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errConfig
	}
	// The company installer uses gva, while preview instances use gva-local.
	if !strings.HasSuffix(u.Path, "/realms/gva") && !strings.HasSuffix(u.Path, "/realms/gva-local") {
		return nil, errConfig
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return nil, errConfig
	}
	issuer := net.JoinHostPort(u.Hostname(), port)
	var proxy string
	if cfg.HTTPProxy != "" {
		p, err := url.Parse(cfg.HTTPProxy)
		if err != nil || p.Hostname() != "127.0.0.1" || "http://"+p.Host != cfg.HTTPProxy || p.User != nil {
			return nil, errConfig
		}
		if n, err := strconv.ParseUint(p.Port(), 10, 16); err != nil || n < 1024 {
			return nil, errConfig
		}
		proxy = p.Host
	}
	return serve(ctx,
		endpoint{privateSocket(cfg.Dir, "control.sock"), func(ctx context.Context, c net.Conn) {
			up, err := dialer.DialContext(ctx, "tcp", cfg.Control)
			if err == nil {
				pipe(c, up)
			}
		}},
		endpoint{privateSocket(cfg.Dir, "issuer.sock"), func(ctx context.Context, c net.Conn) {
			hello := readHello(ctx, c, u.Hostname())
			if len(hello) == 0 {
				return
			}
			up, err := dialIssuer(ctx, proxy, issuer)
			if err != nil {
				return
			}
			_ = up.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err = up.Write(hello); err != nil {
				_ = up.Close()
				return
			}
			pipe(c, up)
		}},
	)
}

// Parse the TLS ClientHello without completing the handshake or writing
// alerts to the browser. Only the configured Keycloak SNI may continue.
type helloReader struct {
	net.Conn
	source io.Reader
}

func (c helloReader) Read(p []byte) (int, error)  { return c.source.Read(p) }
func (c helloReader) Write(p []byte) (int, error) { return len(p), nil }

func readHello(ctx context.Context, c net.Conn, host string) []byte {
	var buf bytes.Buffer
	ok := false
	probe := helloReader{c, io.TeeReader(io.LimitReader(c, 64<<10), &buf)}
	srv := tls.Server(probe, &tls.Config{MinVersion: tls.VersionTLS12, GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		ok = h.ServerName != "" && strings.EqualFold(h.ServerName, host)
		return nil, errConfig
	}})
	_ = srv.HandshakeContext(ctx)
	if !ok {
		return nil
	}
	return buf.Bytes()
}

func dialIssuer(ctx context.Context, proxy, target string) (net.Conn, error) {
	if proxy == "" {
		return dialer.DialContext(ctx, "tcp", target)
	}
	conn, err := dialer.DialContext(ctx, "tcp", proxy)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err = fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		_ = conn.Close()
		return nil, err
	}
	reader := bufio.NewReader(io.LimitReader(conn, 16<<10))
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil || resp.StatusCode != http.StatusOK || reader.Buffered() != 0 {
		_ = conn.Close()
		return nil, errConfig
	}
	return conn, nil
}

type VPN struct {
	Dir                           string
	Subnet                        netip.Prefix
	Port, ControlPort, IssuerPort int
	AlertPort                     int // zero disables the dedicated webhook listener
}

func (v VPN) allowed(ip netip.Addr) bool {
	if !ip.Is4() || !v.Subnet.Contains(ip) || ip.Compare(v.Subnet.Addr().Next()) <= 0 {
		return false
	}
	return v.Subnet.Contains(ip.Next())
}

func StartVPN(ctx context.Context, v VPN) (func(), error) {
	if !v.Subnet.IsValid() || !v.Subnet.Addr().Is4() || !v.Subnet.Addr().IsPrivate() || v.Subnet.Masked() != v.Subnet || v.Subnet.Bits() < 16 || v.Subnet.Bits() > 29 ||
		v.Port == v.ControlPort || v.Port == v.IssuerPort || v.ControlPort == v.IssuerPort {
		return nil, errConfig
	}
	for _, port := range []int{v.Port, v.ControlPort, v.IssuerPort} {
		if port < 1 || port > 65535 {
			return nil, errConfig
		}
	}
	hub := v.Subnet.Addr().Next()
	ingress := func(name string, port int) endpoint {
		return endpoint{func() (net.Listener, error) {
			return net.Listen("tcp4", net.JoinHostPort(hub.String(), strconv.Itoa(port)))
		}, func(ctx context.Context, c net.Conn) {
			peer, err := netip.ParseAddrPort(c.RemoteAddr().String())
			if err != nil || !v.allowed(peer.Addr()) {
				return
			}
			host, err := dialer.DialContext(ctx, "unix", filepath.Join(v.Dir, name))
			if err == nil {
				pipe(c, host)
			}
		}}
	}
	endpoints := []endpoint{
		endpoint{privateSocket(v.Dir, "vpn.sock"), func(ctx context.Context, c net.Conn) {
			var ip [4]byte
			if _, err := io.ReadFull(c, ip[:]); err != nil {
				return
			}
			site := netip.AddrFrom4(ip)
			if !v.allowed(site) {
				return
			}
			d := net.Dialer{Timeout: 5 * time.Second, LocalAddr: &net.TCPAddr{IP: hub.AsSlice()}}
			up, err := d.DialContext(ctx, "tcp4", net.JoinHostPort(site.String(), strconv.Itoa(v.Port)))
			if err == nil {
				pipe(c, up)
			}
		}},
		ingress("control.sock", v.ControlPort), ingress("issuer.sock", v.IssuerPort),
	}
	if p := v.AlertPort; p != 0 {
		if p < 1 || p > 65535 || p == v.Port || p == v.ControlPort || p == v.IssuerPort {
			return nil, errConfig
		}
		endpoints = append(endpoints, ingress("alerts.sock", p))
	}
	return serve(ctx, endpoints...)
}
