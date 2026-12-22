//go:build linux

package window

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

const (
	hyprSocketTimeout = 2 * time.Second
	hyprMaxLineBytes  = 256 * 1024
	watchRetryInitial = 500 * time.Millisecond
	watchRetryMax     = 5 * time.Second
)

// Provider provides event-driven active-window and lock/unlock watching for Hyprland, Sway, and X11.
type Provider struct {
	backend string
}

func New() *Provider {
	p := &Provider{}
	switch {
	case os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "":
		p.backend = "hyprland-ipc"
	case os.Getenv("SWAYSOCK") != "":
		p.backend = "sway-ipc"
	case os.Getenv("DISPLAY") != "":
		p.backend = "x11"
	default:
		p.backend = "none"
	}
	return p
}

func (p *Provider) Capability() providers.CapabilityInfo {
	if p.backend == "none" {
		return providers.CapabilityInfo{Available: false, Backend: "none", Detail: "no Hyprland, Sway, or X11 display detected"}
	}
	return providers.CapabilityInfo{Available: true, Backend: p.backend}
}

func hyprSocket(name string) string {
	sig := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	if sig == "" {
		return ""
	}
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" {
		cand := filepath.Join(xdg, "hypr", sig, name)
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return filepath.Join("/tmp/hypr", sig, name)
}

func (p *Provider) ActiveWindow(ctx context.Context) (providers.WindowInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	switch p.backend {
	case "hyprland-ipc":
		sock := hyprSocket(".socket.sock")
		if sock == "" {
			return providers.WindowInfo{}, fmt.Errorf("hyprland instance signature is empty")
		}
		d := net.Dialer{Timeout: hyprSocketTimeout}
		conn, err := d.DialContext(ctx, "unix", sock)
		if err != nil {
			return providers.WindowInfo{}, err
		}
		defer conn.Close()
		deadline := time.Now().Add(hyprSocketTimeout)
		if cd, ok := ctx.Deadline(); ok && cd.Before(deadline) {
			deadline = cd
		}
		_ = conn.SetDeadline(deadline)
		if _, err := conn.Write([]byte("j/activewindow")); err != nil {
			return providers.WindowInfo{}, err
		}
		var resp struct {
			Class     string `json:"class"`
			Title     string `json:"title"`
			Workspace struct {
				Name string `json:"name"`
			} `json:"workspace"`
		}
		if err := json.NewDecoder(conn).Decode(&resp); err != nil {
			return providers.WindowInfo{}, err
		}
		return providers.WindowInfo{AppID: resp.Class, Class: resp.Class, Title: resp.Title, Workspace: resp.Workspace.Name}, nil
	case "sway-ipc":
		out, err := exec.CommandContext(ctx, "swaymsg", "-t", "get_tree").Output()
		if err != nil {
			return providers.WindowInfo{}, err
		}
		return findSwayFocused(out), nil
	case "x11":
		out, err := exec.CommandContext(ctx, "xdotool", "getactivewindow", "getwindowname").Output()
		if err != nil {
			return providers.WindowInfo{}, err
		}
		return providers.WindowInfo{Title: strings.TrimSpace(string(out))}, nil
	default:
		return providers.WindowInfo{}, fmt.Errorf("window backend unavailable")
	}
}

func findSwayFocused(tree []byte) providers.WindowInfo {
	var root map[string]any
	if json.Unmarshal(tree, &root) != nil {
		return providers.WindowInfo{}
	}
	var walk func(n map[string]any) (providers.WindowInfo, bool)
	walk = func(n map[string]any) (providers.WindowInfo, bool) {
		if f, _ := n["focused"].(bool); f {
			appID, _ := n["app_id"].(string)
			name, _ := n["name"].(string)
			return providers.WindowInfo{AppID: appID, Title: name}, true
		}
		for _, k := range []string{"nodes", "floating_nodes"} {
			if arr, ok := n[k].([]any); ok {
				for _, child := range arr {
					if m, ok := child.(map[string]any); ok {
						if info, ok := walk(m); ok {
							return info, true
						}
					}
				}
			}
		}
		return providers.WindowInfo{}, false
	}
	res, _ := walk(root)
	return res
}

func (p *Provider) Watch(ctx context.Context, out chan<- providers.WindowEvent) error {
	if ctx == nil {
		ctx = context.Background()
	}
	wCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Event-driven systemd-logind Lock/Unlock listener over D-Bus (zero busy polling).
	go watchLogindLock(wCtx, out)

	if p.backend == "hyprland-ipc" {
		backoff := watchRetryInitial
		d := net.Dialer{Timeout: hyprSocketTimeout}
		for wCtx.Err() == nil {
			sock := hyprSocket(".socket2.sock")
			if sock != "" {
				conn, err := d.DialContext(wCtx, "unix", sock)
				if err == nil {
					backoff = watchRetryInitial
					readDone := make(chan struct{})
					go func() {
						select {
						case <-wCtx.Done():
							_ = conn.Close()
						case <-readDone:
						}
					}()
					sc := bufio.NewScanner(conn)
					sc.Buffer(make([]byte, 0, 16*1024), hyprMaxLineBytes)
					for sc.Scan() {
						line := sc.Text()
						if strings.HasPrefix(line, "activewindow>>") {
							rest := strings.TrimPrefix(line, "activewindow>>")
							parts := strings.SplitN(rest, ",", 2)
							info := providers.WindowInfo{AppID: parts[0], Class: parts[0]}
							if len(parts) > 1 {
								info.Title = parts[1]
							}
							select {
							case out <- providers.WindowEvent{Kind: "active_window", Window: info}:
							case <-wCtx.Done():
								close(readDone)
								_ = conn.Close()
								return nil
							}
						}
					}
					close(readDone)
					_ = conn.Close()
				}
			}
			if wCtx.Err() != nil {
				return nil
			}
			timer := time.NewTimer(backoff)
			select {
			case <-wCtx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			if backoff < watchRetryMax {
				backoff *= 2
				if backoff > watchRetryMax {
					backoff = watchRetryMax
				}
			}
		}
		return nil
	}
	<-wCtx.Done()
	return nil
}

func watchLogindLock(ctx context.Context, out chan<- providers.WindowEvent) {
	conn, err := dbus.SystemBus()
	if err != nil {
		return
	}
	matchOpt := dbus.WithMatchInterface("org.freedesktop.login1.Session")
	if err := conn.AddMatchSignal(matchOpt); err != nil {
		return
	}
	defer func() { _ = conn.RemoveMatchSignal(matchOpt) }()
	ch := make(chan *dbus.Signal, 16)
	conn.Signal(ch)
	defer conn.RemoveSignal(ch)
	for {
		select {
		case <-ctx.Done():
			return
		case sig := <-ch:
			if sig == nil {
				continue
			}
			switch sig.Name {
			case "org.freedesktop.login1.Session.Lock":
				select {
				case out <- providers.WindowEvent{Kind: "lock"}:
				case <-ctx.Done():
					return
				}
			case "org.freedesktop.login1.Session.Unlock":
				select {
				case out <- providers.WindowEvent{Kind: "unlock"}:
				case <-ctx.Done():
					return
				}
			}
		}
	}
}

var (
	safeAppIDRE     = regexp.MustCompile(`^[A-Za-z0-9._ -]{1,128}$`)
	safeWorkspaceRE = regexp.MustCompile(`^[A-Za-z0-9._:+-]{1,32}$`)
)

func isSafeWorkspaceTarget(target string) bool {
	return safeWorkspaceRE.MatchString(target) && !strings.HasPrefix(target, "-")
}

func (p *Provider) FocusWindow(ctx context.Context, appID string) error {
	if !safeAppIDRE.MatchString(appID) {
		return fmt.Errorf("invalid appID characters")
	}
	if p.backend == "hyprland-ipc" {
		return exec.CommandContext(ctx, "hyprctl", "dispatch", "focuswindow", "class:"+appID).Run()
	}
	if p.backend == "sway-ipc" {
		return exec.CommandContext(ctx, "swaymsg", fmt.Sprintf(`[app_id="%s"] focus`, appID)).Run()
	}
	return fmt.Errorf("focus window unsupported on %s", p.backend)
}

func (p *Provider) CloseActive(ctx context.Context) error {
	if p.backend == "hyprland-ipc" {
		return exec.CommandContext(ctx, "hyprctl", "dispatch", "killactive").Run()
	}
	if p.backend == "sway-ipc" {
		return exec.CommandContext(ctx, "swaymsg", "kill").Run()
	}
	return fmt.Errorf("close active unsupported on %s", p.backend)
}

func (p *Provider) SwitchWorkspace(ctx context.Context, target string) error {
	if !isSafeWorkspaceTarget(target) {
		return fmt.Errorf("invalid workspace target")
	}
	if p.backend == "hyprland-ipc" {
		return exec.CommandContext(ctx, "hyprctl", "dispatch", "workspace", target).Run()
	}
	if p.backend == "sway-ipc" {
		return exec.CommandContext(ctx, "swaymsg", "workspace", target).Run()
	}
	return fmt.Errorf("workspace switch unsupported on %s", p.backend)
}
