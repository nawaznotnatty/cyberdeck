package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

type adminSummary struct {
	CPUPercent       float64                        `json:"cpuPercent"`
	MemPercent       float64                        `json:"memPercent"`
	AgentsRunning    int                            `json:"agentsRunning"`
	AgentsBlocked    int                            `json:"agentsBlocked"`
	PendingApprovals int                            `json:"pendingApprovals"`
	Beacons          map[string]domain.BeaconStatus `json:"beacons"`
	HostState        string                         `json:"hostState"`
	Tally            domain.TallyState              `json:"tally"`
	Focus            domain.FocusState              `json:"focus"`
}

func runStatusCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	shortMode := fs.Bool("short", true, "Print compact single-line summary for shell prompts / status bars")
	configDir := fs.String("config", defaultStateDir(), "Cyberdeck configuration/state directory")
	adminAddr := fs.String("bind-admin", "127.0.0.1:9444", "Loopback admin bind address")
	jsonOut := fs.Bool("json", false, "Print raw summary JSON")
	strict := fs.Bool("strict", false, "Exit with code 1 when daemon is offline")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	_ = *shortMode

	raw, summary, err := fetchAdminSummary(context.Background(), *configDir, *adminAddr)
	if err != nil {
		if *strict {
			fmt.Fprintln(stderr, "ERROR:", err)
			return 1
		}
		if *jsonOut {
			fmt.Fprintln(stdout, `{"offline":true}`)
		} else {
			fmt.Fprintln(stdout, "CYBERDECK OFFLINE")
		}
		return 0
	}

	if *jsonOut {
		fmt.Fprintln(stdout, strings.TrimSpace(string(raw)))
		return 0
	}

	fmt.Fprintln(stdout, formatShortSummary(summary))
	return 0
}

func fetchAdminSummary(ctx context.Context, configDir, adminAddr string) ([]byte, adminSummary, error) {
	baseURL, err := adminBaseURL(adminAddr)
	if err != nil {
		return nil, adminSummary{}, err
	}
	secret, err := readLaunchSecret(configDir)
	if err != nil {
		return nil, adminSummary{}, fmt.Errorf("daemon offline (launch secret unavailable: %w)", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, baseURL+"/admin/v1/summary", nil)
	if err != nil {
		return nil, adminSummary{}, err
	}
	req.Header.Set(security.LaunchSecretHeader, secret)

	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Do(req)
	if err != nil {
		return nil, adminSummary{}, fmt.Errorf("daemon unreachable: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return nil, adminSummary{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, adminSummary{}, fmt.Errorf("admin summary HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var s adminSummary
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, adminSummary{}, fmt.Errorf("decode summary: %w", err)
	}
	return raw, s, nil
}

func formatShortSummary(s adminSummary) string {
	cpu := int(math.Round(s.CPUPercent))
	if cpu < 0 {
		cpu = 0
	}
	agents := s.AgentsRunning + s.AgentsBlocked
	agentWord := "AGENTS"
	if agents == 1 {
		agentWord = "AGENT"
	}
	approvals := s.PendingApprovals
	approvalWord := "APPROVALS"
	if approvals == 1 {
		approvalWord = "APPROVAL"
	}
	return fmt.Sprintf("CPU %d%% · %d %s · %d %s", cpu, agents, agentWord, approvals, approvalWord)
}
