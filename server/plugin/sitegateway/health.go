package sitegateway

import (
	"context"
	"net/http"
	"time"
)

// ReportHealth refreshes the control plane's route readiness using the actual
// mTLS path from this gateway to the registered Nightingale listener.
func (g *Gateway) ReportHealth(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		g.reportHealthOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (g *Gateway) reportHealthOnce(ctx context.Context) {
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	healthy := g.nightHealthy(probeCtx)
	cancel()
	reportCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	// The receiver expires reports when this gateway or the connection to the console
	// disappears, so stale successful probes cannot open the site indefinitely.
	control, _ := g.peers()
	_ = control.call(reportCtx, "/api/site-control/gateway/health", struct {
		Healthy       bool `json:"healthy"`
		LocalWebScope bool `json:"localWebScope"`
	}{Healthy: healthy, LocalWebScope: true}, http.StatusNoContent, nil)
}

func (g *Gateway) nightHealthy(ctx context.Context) bool {
	_, night := g.peers()
	u := *night.origin
	u.Path = "/site/v17/health"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return false
	}
	resp, err := night.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent
}
