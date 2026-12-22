package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

func runWatchCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	tileID := fs.String("tile", "default", "Beacon tile ID")
	configDir := fs.String("config", defaultStateDir(), "Cyberdeck configuration/state directory")
	adminAddr := fs.String("bind-admin", "127.0.0.1:9444", "Loopback admin bind address")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	cmdArgs := fs.Args()
	if len(cmdArgs) == 0 {
		fmt.Fprintln(stderr, "usage: cyberdeck watch [--tile <id>] [--config <dir>] [--bind-admin <addr>] -- <cmd> [args...]")
		return 2
	}

	cmdDisplay := strings.Join(cmdArgs, " ")
	startedAt := time.Now().UTC()

	postBeaconBestEffort(*configDir, *adminAddr, domain.BeaconStatus{
		TileID:    *tileID,
		State:     "running",
		Command:   cmdDisplay,
		StartedAt: startedAt,
	})

	outCap := &lineCaptureWriter{downstream: stdout}
	errCap := &lineCaptureWriter{downstream: stderr}

	cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	cmd.Stdout = outCap
	cmd.Stderr = errCap

	runErr := cmd.Run()
	durationMs := time.Since(startedAt).Milliseconds()
	if durationMs < 0 {
		durationMs = 0
	}

	exitCode := 0
	state := "pass"
	if runErr != nil {
		state = "fail"
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 127
			fmt.Fprintln(stderr, runErr)
		}
	}

	lastLine := ""
	if state == "fail" {
		lastLine = errCap.LastLine()
		if lastLine == "" {
			lastLine = outCap.LastLine()
		}
		if lastLine == "" && runErr != nil {
			lastLine = runErr.Error()
		}
	} else {
		lastLine = outCap.LastLine()
		if lastLine == "" {
			lastLine = errCap.LastLine()
		}
	}

	postBeaconBestEffort(*configDir, *adminAddr, domain.BeaconStatus{
		TileID:     *tileID,
		State:      state,
		Command:    cmdDisplay,
		ExitCode:   exitCode,
		DurationMs: durationMs,
		LastLine:   lastLine,
		StartedAt:  startedAt,
	})

	return exitCode
}

func postBeaconBestEffort(configDir, adminAddr string, status domain.BeaconStatus) {
	baseURL, err := adminBaseURL(adminAddr)
	if err != nil {
		return
	}
	secret, err := readLaunchSecret(configDir)
	if err != nil {
		return
	}
	body, err := json.Marshal(status)
	if err != nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/admin/v1/beacon", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(security.LaunchSecretHeader, secret)

	client := &http.Client{Timeout: 1200 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}

type lineCaptureWriter struct {
	mu         sync.Mutex
	downstream io.Writer
	partial    []byte
	lastLine   string
}

func (w *lineCaptureWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	for _, b := range p {
		if b == '\n' || b == '\r' {
			w.flushPartialLocked()
			continue
		}
		if len(w.partial) < 512+utf8.UTFMax {
			w.partial = append(w.partial, b)
		}
	}
	w.mu.Unlock()

	if w.downstream != nil {
		return w.downstream.Write(p)
	}
	return len(p), nil
}

func (w *lineCaptureWriter) flushPartialLocked() {
	if len(w.partial) == 0 {
		return
	}
	line := strings.TrimSpace(truncateUTF8Bytes(string(w.partial), 512))
	w.partial = w.partial[:0]
	if line != "" {
		w.lastLine = line
	}
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for n < len(s) {
		_, size := utf8.DecodeRuneInString(s[n:])
		if n+size > maxBytes {
			break
		}
		n += size
	}
	return s[:n]
}

func (w *lineCaptureWriter) LastLine() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flushPartialLocked()
	return w.lastLine
}
