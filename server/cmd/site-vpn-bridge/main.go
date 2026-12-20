// Run in the OpenVPN server's network namespace, with a private socket
// directory shared with GVA. No TLS keys or Docker socket are required.
package main

import (
	"context"
	"flag"
	"log"
	"net/netip"
	"os"
	"os/signal"
	"syscall"

	"github.com/flipped-aurora/gin-vue-admin/server/internal/sitebridge"
)

func main() {
	var cfg sitebridge.VPN
	network := flag.String("subnet", "", "dedicated OpenVPN IPv4 network")
	flag.StringVar(&cfg.Dir, "dir", "/run/site-bridge", "private shared socket directory")
	flag.IntVar(&cfg.Port, "site-port", 8443, "Nightingale mTLS port")
	flag.IntVar(&cfg.ControlPort, "control-port", 30445, "machine mTLS port on the VPN")
	flag.IntVar(&cfg.IssuerPort, "issuer-port", 30446, "Keycloak TLS port on the VPN")
	flag.IntVar(&cfg.AlertPort, "alert-port", 0, "optional alarm port on the VPN")
	flag.Parse()
	var err error
	cfg.Subnet, err = netip.ParsePrefix(*network)
	if err != nil {
		log.Fatal("specify -subnet")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	stop, err := sitebridge.StartVPN(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	<-ctx.Done()
	stop()
}
