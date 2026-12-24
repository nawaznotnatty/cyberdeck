package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	ansiReset   = "\x1b[0m"
	ansiBold    = "\x1b[1m"
	ansiDim     = "\x1b[2m"
	ansiCrimson = "\x1b[38;2;215;25;33m"
	ansiPaper   = "\x1b[38;2;244;244;244m"
	ansiMuted   = "\x1b[38;2;142;142;142m"
)

func runTUICmd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("tui", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configDir := fs.String("config", defaultStateDir(), "Cyberdeck configuration/state directory")
	adminAddr := fs.String("bind-admin", "127.0.0.1:9444", "Loopback admin bind address")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if _, err := adminBaseURL(*adminAddr); err != nil {
		fmt.Fprintln(stderr, "ERROR:", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return runTUILoop(ctx, *configDir, *adminAddr, 1*time.Second, stdin, stdout)
}

func runTUILoop(ctx context.Context, configDir, adminAddr string, pollInterval time.Duration, stdin io.Reader, stdout io.Writer) int {
	if pollInterval <= 0 {
		pollInterval = 1 * time.Second
	}
	restore, isTTY := enableRawTerminal(stdin, stdout)
	defer restore()

	if isTTY {
		_, _ = io.WriteString(stdout, "\x1b[?1049h\x1b[?25l")
		defer func() {
			_, _ = io.WriteString(stdout, "\x1b[?25h\x1b[?1049l")
		}()
	}

	keyCh := make(chan byte, 16)
	if stdin != nil {
		go func() {
			buf := make([]byte, 1)
			for {
				n, err := stdin.Read(buf)
				if n > 0 {
					select {
					case keyCh <- buf[0]:
					case <-ctx.Done():
						return
					}
				}
				if err != nil {
					select {
					case keyCh <- 'q':
					case <-ctx.Done():
					}
					return
				}
			}
		}()
	}

	renderOnce := func() {
		_, summary, err := fetchAdminSummary(ctx, configDir, adminAddr)
		cols, _ := queryTerminalSize(stdout)
		frame := renderTUIFrame(summary, err, adminAddr, time.Now(), cols, isTTY)
		_, _ = io.WriteString(stdout, frame)
	}

	renderOnce()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return 0
		case <-ticker.C:
			renderOnce()
		case b := <-keyCh:
			switch b {
			case 'q', 'Q', 0x03: // 'q', 'Q', Ctrl+C
				return 0
			case 'r', 'R':
				renderOnce()
			}
		}
	}
}

func renderTUIFrame(s adminSummary, fetchErr error, adminAddr string, now time.Time, cols int, clearScreen bool) string {
	if cols < 52 {
		cols = 52
	}
	if cols > 100 {
		cols = 100
	}
	var b strings.Builder
	if clearScreen {
		b.WriteString("\x1b[H\x1b[2J")
	}

	rule := strings.Repeat("-", cols)
	hostState := strings.ToUpper(strings.TrimSpace(sanitizeTerminalText(s.HostState)))
	if hostState == "" {
		if fetchErr != nil {
			hostState = "OFFLINE"
		} else {
			hostState = "ACTIVE"
		}
	}

	b.WriteString(ansiCrimson + "●" + ansiReset + " ")
	b.WriteString(ansiBold + ansiPaper + "CYBERDECK // TUI MONITOR" + ansiReset)
	b.WriteString("  " + ansiMuted + now.Format("15:04:05") + ansiReset)
	b.WriteString("  [" + hostState + "]")
	b.WriteString("  " + ansiMuted + sanitizeTerminalText(adminAddr) + ansiReset + "\n")
	b.WriteString(ansiDim + rule + ansiReset + "\n")

	if fetchErr != nil {
		b.WriteString(ansiCrimson + "STATUS  OFFLINE" + ansiReset + " // " + sanitizeTerminalText(fetchErr.Error()) + "\n")
		b.WriteString(ansiDim + rule + ansiReset + "\n")
		b.WriteString(ansiMuted + "[R] REFRESH   [Q / CTRL+C] QUIT" + ansiReset + "\n")
		return b.String()
	}

	b.WriteString(fmt.Sprintf("CPU     %s %5.1f%%\n", renderSegmentedDotsANSI(s.CPUPercent, 20, s.CPUPercent >= 85), s.CPUPercent))
	b.WriteString(fmt.Sprintf("RAM     %s %5.1f%%\n", renderSegmentedDotsANSI(s.MemPercent, 20, s.MemPercent >= 85), s.MemPercent))
	b.WriteString("\n")

	agentsTotal := s.AgentsRunning + s.AgentsBlocked
	agentLine := fmt.Sprintf("AGENTS  %d TOTAL (%d RUNNING", agentsTotal, s.AgentsRunning)
	if s.AgentsBlocked > 0 {
		agentLine += ", " + ansiCrimson + fmt.Sprintf("%d BLOCKED", s.AgentsBlocked) + ansiReset
	} else {
		agentLine += ", 0 BLOCKED"
	}
	agentLine += ")"
	b.WriteString(agentLine + "\n")

	if s.PendingApprovals > 0 {
		b.WriteString(ansiCrimson + fmt.Sprintf("APPROVALS  %d PENDING (ACTION REQUIRED)", s.PendingApprovals) + ansiReset + "\n")
	} else {
		b.WriteString("APPROVALS  0 PENDING\n")
	}

	var tallyBadges []string
	if s.Tally.OnAir {
		tallyBadges = append(tallyBadges, ansiCrimson+"[ON AIR]"+ansiReset)
	}
	if s.Tally.OnCall || s.Focus.InMeeting {
		tallyBadges = append(tallyBadges, ansiCrimson+"[IN MEETING]"+ansiReset)
	}
	if s.Tally.Muted {
		tallyBadges = append(tallyBadges, "[MUTED]")
	}
	if len(tallyBadges) == 0 {
		tallyBadges = append(tallyBadges, ansiMuted+"[STANDBY]"+ansiReset)
	}
	focusMode := strings.ToUpper(strings.TrimSpace(sanitizeTerminalText(s.Focus.Mode)))
	if focusMode == "" {
		focusMode = "IDLE"
	}
	b.WriteString(fmt.Sprintf("TALLY   %s   FOCUS: %s", strings.Join(tallyBadges, " "), focusMode))
	if s.Focus.RemainingSec > 0 {
		b.WriteString(fmt.Sprintf(" (%02d:%02d)", s.Focus.RemainingSec/60, s.Focus.RemainingSec%60))
	}
	b.WriteString("\n\n")

	b.WriteString(ansiBold + "BEACONS" + ansiReset + "\n")
	if len(s.Beacons) == 0 {
		b.WriteString("  " + ansiMuted + "(none reported)" + ansiReset + "\n")
	} else {
		keys := make([]string, 0, len(s.Beacons))
		for k := range s.Beacons {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			bc := s.Beacons[k]
			st := strings.ToUpper(strings.TrimSpace(sanitizeTerminalText(bc.State)))
			if st == "" {
				st = "IDLE"
			}
			stFormatted := st
			if st == "FAIL" || st == "RUNNING" {
				stFormatted = ansiCrimson + st + ansiReset
			}
			cleanKey := truncateString(sanitizeTerminalText(k), 12)
			cleanCmd := truncateString(sanitizeTerminalText(bc.Command), 32)
			line := fmt.Sprintf("  %-12s [%s] %s", cleanKey, stFormatted, cleanCmd)
			if bc.LastLine != "" {
				line += " // " + ansiMuted + truncateString(sanitizeTerminalText(bc.LastLine), 36) + ansiReset
			}
			b.WriteString(line + "\n")
		}
	}

	b.WriteString(ansiDim + rule + ansiReset + "\n")
	b.WriteString(ansiMuted + "[R] REFRESH   [Q / CTRL+C] QUIT" + ansiReset + "\n")
	return b.String()
}

func renderSegmentedDotsANSI(pct float64, segments int, hot bool) string {
	if pct < 0 || math.IsNaN(pct) {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	lit := int(math.Round((pct / 100.0) * float64(segments)))
	var b strings.Builder
	for i := 0; i < segments; i++ {
		if i < lit {
			if hot {
				b.WriteString(ansiCrimson + "●" + ansiReset)
			} else {
				b.WriteString(ansiPaper + "●" + ansiReset)
			}
		} else {
			b.WriteString(ansiMuted + "○" + ansiReset)
		}
	}
	return b.String()
}

func truncateString(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max <= 3 {
		return string(runes[:max])
	}
	return string(runes[:max-3]) + "..."
}

func sanitizeTerminalText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		if s[i] == 0x1b { // ESC
			i++
			if i < len(s) {
				switch s[i] {
				case '[': // CSI sequence: ESC [ params intermediates final(@-~)
					i++
					for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
						i++
					}
					if i < len(s) {
						i++
					}
				case ']': // OSC sequence: ESC ] ... BEL or ST (ESC \)
					i++
					for i < len(s) {
						if s[i] == 0x07 {
							i++
							break
						}
						if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
							i += 2
							break
						}
						i++
					}
				default:
					i++
				}
			}
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
