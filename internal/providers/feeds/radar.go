package feeds

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func (p *Provider) probeService(ctx context.Context, sp ServiceProbe) providers.ServiceStatus {
	start := time.Now()
	res := providers.ServiceStatus{Name: sp.Name, Target: sp.Target}
	if strings.HasPrefix(sp.Target, "http://") || strings.HasPrefix(sp.Target, "https://") {
		req, err := http.NewRequestWithContext(ctx, "GET", sp.Target, nil)
		if err != nil {
			res.Detail = err.Error()
			return res
		}
		resp, err := p.client.Do(req)
		res.LatencyMs = time.Since(start).Milliseconds()
		if err != nil {
			res.Detail = err.Error()
			return res
		}
		_ = resp.Body.Close()
		res.Up = resp.StatusCode < 500
		res.Detail = resp.Status
		return res
	}
	addr := strings.TrimPrefix(sp.Target, "tcp://")
	d := net.Dialer{Timeout: 1500 * time.Millisecond}
	conn, err := d.DialContext(ctx, "tcp", addr)
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		res.Detail = err.Error()
		return res
	}
	_ = conn.Close()
	res.Up = true
	res.Detail = "open"
	return res
}
