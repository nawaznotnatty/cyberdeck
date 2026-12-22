package feeds

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func (p *Provider) probeService(ctx context.Context, sp ServiceProbe) providers.ServiceStatus {
	start := time.Now()
	res := providers.ServiceStatus{Name: sp.Name, Target: sp.Target}
	rawTarget := strings.TrimSpace(sp.Target)
	u, err := url.Parse(rawTarget)
	if err != nil {
		res.Detail = err.Error()
		return res
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https":
		if u.Hostname() == "" {
			res.Detail = "probe URL host is empty"
			return res
		}
		u.Scheme = scheme
		req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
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
	case "tcp":
		addr := u.Host
		if addr == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			res.Detail = "invalid tcp probe target"
			return res
		}
		if _, _, splitErr := net.SplitHostPort(addr); splitErr != nil {
			res.Detail = fmt.Sprintf("invalid tcp addr: %v", splitErr)
			return res
		}
		dialFn := p.dialContext
		if dialFn == nil {
			dialFn = newSafeDialContext(net.DefaultResolver, feedDialTimeout)
		}
		conn, err := dialFn(ctx, "tcp", addr)
		res.LatencyMs = time.Since(start).Milliseconds()
		if err != nil {
			res.Detail = err.Error()
			return res
		}
		_ = conn.Close()
		res.Up = true
		res.Detail = "open"
		return res
	default:
		res.Detail = fmt.Sprintf("unsupported probe scheme %q", u.Scheme)
		return res
	}
}
