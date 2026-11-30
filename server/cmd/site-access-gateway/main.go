package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/plugin/sitegateway"
)

type config struct {
	Listen          string             `json:"listen"`
	CertificateFile string             `json:"certificateFile"`
	KeyFile         string             `json:"keyFile"`
	Gateway         sitegateway.Config `json:"gateway"`
}

func main() {
	path := flag.String("config", "", "path to the site gateway JSON configuration")
	flag.Parse()
	if *path == "" {
		log.Fatal("-config is required")
	}
	if err := run(*path); err != nil {
		log.Fatal(err)
	}
}

func run(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return errors.New("cannot open site gateway configuration")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 64*1024 {
		return errors.New("site gateway configuration must be a private regular file up to 64 KiB")
	}
	var cfg config
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&cfg) != nil || decoder.Decode(new(any)) != io.EOF {
		return errors.New("invalid site gateway configuration")
	}
	if cfg.Listen == "" || cfg.CertificateFile == "" || cfg.KeyFile == "" {
		return errors.New("listen, certificateFile and keyFile are required")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	setupCtx, setupCancel := context.WithTimeout(ctx, 15*time.Second)
	handler, err := sitegateway.New(setupCtx, cfg.Gateway)
	setupCancel()
	if err != nil {
		return err
	}
	certificate, err := tls.LoadX509KeyPair(cfg.CertificateFile, cfg.KeyFile)
	if err != nil {
		return errors.New("cannot load browser server certificate and key")
	}
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	server := &http.Server{Addr: cfg.Listen, Handler: handler,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}},
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second,
		WriteTimeout: 35 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 32 * 1024,
	}
	done := make(chan error, 1)
	go func() { done <- server.ServeTLS(listener, "", "") }()
	go handler.ReportHealth(ctx)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	}
}
