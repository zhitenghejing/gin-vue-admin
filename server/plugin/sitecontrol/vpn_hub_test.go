package sitecontrol

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVPNHubManagesSelectedSessionsAndRevision(t *testing.T) {
	// Keep the Unix socket pathname below Linux's limit regardless of TMPDIR nesting.
	dir, err := os.MkdirTemp("", "vpn-hub-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	hub := &vpnHub{dir: dir}
	original := vpnHubSettings{Ping: 10, Timeout: 60, Verb: 3}
	require.NoError(t, hub.write(original.render()))
	listener, err := net.Listen("unix", filepath.Join(dir, "management.sock"))
	require.NoError(t, err)
	defer listener.Close()
	commands := make(chan string, 10)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			scanner := bufio.NewScanner(conn)
			for scanner.Scan() {
				command := scanner.Text()
				commands <- command
				switch command {
				case "status 3":
					_, _ = fmt.Fprint(conn, ">INFO:Management\nHEADER\tCLIENT_LIST\tCommon Name\tReal Address\tVirtual Address\tBytes Received\tBytes Sent\tConnected Since (time_t)\tClient ID\nCLIENT_LIST\tsite\t192.0.2.2:1194\t10.253.217.10\t20\t30\t1700000000\t42\nEND\n")
				case "client-kill 42", "signal SIGHUP":
					_, _ = fmt.Fprintln(conn, "SUCCESS: command accepted")
				default:
					_, _ = fmt.Fprintln(conn, "ERROR: unknown command")
				}
			}
			_ = conn.Close()
		}
	}()
	ctx := context.Background()
	view, err := hub.overview(ctx)
	require.NoError(t, err)
	require.Len(t, view.Clients, 1)
	require.Equal(t, uint64(20), view.Clients[0].Received)
	require.Equal(t, "10.253.217.10", view.Clients[0].VirtualAddress)
	_, err = hub.disconnect(ctx, view.Clients[0].Session)
	require.NoError(t, err)
	_, err = hub.save(ctx, view.Config.Revision, vpnHubSettings{Ping: 20, Timeout: 30, Verb: 3})
	require.ErrorIs(t, err, ErrInvalid)
	cfg, err := hub.save(ctx, view.Config.Revision, vpnHubSettings{Ping: 20, Timeout: 60, Verb: 4})
	require.NoError(t, err)
	require.Equal(t, "keepalive 20 60\nverb 4\n", cfg.File)
	_, err = hub.save(ctx, view.Config.Revision, original)
	require.ErrorIs(t, err, ErrConflict)
	for _, expected := range []string{"status 3", "status 3", "client-kill 42", "signal SIGHUP"} {
		select {
		case command := <-commands:
			require.Equal(t, expected, command)
		default:
			t.Fatalf("expected command %q", expected)
		}
	}
}
