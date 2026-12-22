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
	"path/filepath"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/infra/hooks"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

func runInstallHooksCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("install-hooks", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configDir := fs.String("config", defaultStateDir(), "Cyberdeck configuration/state directory")
	adminAddr := fs.String("bind-admin", "127.0.0.1:9444", "Loopback admin bind address")
	targetDir := fs.String("target-dir", "", "Override target agent config directory (defaults to ~/.<agent>)")
	dryRun := fs.Bool("dry-run", false, "Preview generated hook config without writing files")
	uninstall := fs.Bool("uninstall", false, "Remove Cyberdeck hooks while preserving user configuration")
	jsonOut := fs.Bool("json", false, "Output result as JSON")

	var agentPositional string
	parseArgs := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		agentPositional = args[0]
		parseArgs = args[1:]
	}
	if err := fs.Parse(parseArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if agentPositional == "" && fs.NArg() > 0 {
		agentPositional = fs.Arg(0)
	}
	if strings.TrimSpace(agentPositional) == "" {
		fmt.Fprintln(stderr, "usage: cyberdeck install-hooks <claude|codex|gemini> [--config <dir>] [--bind-admin <addr>] [--dry-run] [--uninstall]")
		return 2
	}

	opts := hooks.Options{
		Agent:     agentPositional,
		TargetDir: *targetDir,
		ConfigDir: *configDir,
		AdminAddr: *adminAddr,
		DryRun:    *dryRun,
	}

	var (
		res hooks.Result
		err error
	)
	if *uninstall {
		res, err = hooks.Uninstall(opts)
	} else {
		res, err = hooks.Install(opts)
	}
	if err != nil {
		fmt.Fprintln(stderr, "ERROR:", err)
		return 1
	}

	if *jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return 0
	}

	modeTag := ""
	if res.DryRun {
		modeTag = " (dry-run)"
	}
	fmt.Fprintf(stdout, "%s %s hooks%s -> %s (changed=%v)\n", res.Action, res.Agent, modeTag, res.ConfigPath, res.Changed)
	if res.DryRun && res.Content != "" {
		fmt.Fprintln(stdout, res.Content)
	}
	return 0
}

func runHookEventCmd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("hook-event", flag.ContinueOnError)
	fs.SetOutput(stderr)
	agentFlag := fs.String("agent", "", "Agent CLI name (claude|codex|gemini)")
	configDir := fs.String("config", defaultStateDir(), "Cyberdeck configuration/state directory")
	adminAddr := fs.String("bind-admin", "127.0.0.1:9444", "Loopback admin bind address")
	strict := fs.Bool("strict", false, "Exit non-zero if Cyberdeck daemon is offline or unreachable")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	agent := strings.ToLower(strings.TrimSpace(*agentFlag))
	if agent == "" {
		agent = "claude"
	}

	var raw []byte
	if stdin != nil {
		b, err := io.ReadAll(io.LimitReader(stdin, 256<<10))
		if err == nil {
			raw = bytes.TrimSpace(b)
		}
	}
	// Codex notify hooks may pass the JSON payload as a trailing positional argument.
	if len(raw) == 0 && fs.NArg() > 0 {
		raw = []byte(strings.TrimSpace(fs.Arg(0)))
	}

	payload := parseHookPayload(raw)
	tileArgs, stepArgs := mapHookPayloadToMCP(agent, payload)

	baseURL, err := adminBaseURL(*adminAddr)
	if err != nil {
		fmt.Fprintln(stderr, "ERROR:", err)
		if *strict {
			return 1
		}
		return 0
	}

	secret, err := readLaunchSecret(*configDir)
	if err != nil {
		if *strict {
			fmt.Fprintf(stderr, "ERROR: read launch secret: %v\n", err)
			return 1
		}
		return 0
	}

	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	client := &http.Client{Timeout: 1500 * time.Millisecond}

	if err := callMCPTool(ctx, client, baseURL, secret, "cyberdeck_set_tile_status", tileArgs, 1); err != nil {
		if *strict {
			fmt.Fprintf(stderr, "ERROR: mcp tile update: %v\n", err)
			return 1
		}
		return 0
	}
	if stepArgs != nil {
		if err := callMCPTool(ctx, client, baseURL, secret, "cyberdeck_report_step", stepArgs, 2); err != nil && *strict {
			fmt.Fprintf(stderr, "ERROR: mcp step report: %v\n", err)
			return 1
		}
	}
	_ = stdout
	return 0
}

func parseHookPayload(raw []byte) map[string]any {
	out := map[string]any{}
	if len(bytes.TrimSpace(raw)) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}

func mapHookPayloadToMCP(agent string, payload map[string]any) (tileArgs map[string]any, stepArgs map[string]any) {
	eventName := firstString(payload, "hook_event_name", "event", "type", "hookEventName")
	toolName := firstString(payload, "tool_name", "toolName", "currentTool", "tool")
	cwd := firstString(payload, "cwd", "workspace", "projectDir")
	repo := firstString(payload, "repo")
	if repo == "" && cwd != "" {
		repo = filepath.Base(cwd)
	}
	branch := firstString(payload, "branch")
	model := firstString(payload, "model")
	msg := firstString(payload, "message", "last-assistant-message", "lastAssistantMessage", "summary", "reason")
	notifType := firstString(payload, "notification_type", "notificationType")

	tileID := firstString(payload, "tileId", "tile_id")
	if tileID == "" {
		tileID = "agent-" + agent
	}

	state := strings.ToLower(firstString(payload, "state"))
	switch state {
	case "idle", "running", "blocked", "done", "error":
	default:
		state = deriveAgentState(eventName, notifType, msg)
	}

	if msg == "" {
		switch {
		case toolName != "" && eventName != "":
			msg = eventName + ": " + toolName
		case toolName != "":
			msg = "Running " + toolName
		case eventName != "":
			msg = eventName
		default:
			msg = "Hook event received"
		}
	}

	var agentName string
	if len(agent) <= 1 {
		agentName = strings.ToUpper(agent)
	} else {
		agentName = strings.ToUpper(agent[:1]) + agent[1:]
	}

	tileArgs = map[string]any{
		"tileId":    tileID,
		"state":     state,
		"agentName": agentName,
		"message":   msg,
		"badge":     strings.ToUpper(agent),
	}
	if toolName != "" {
		tileArgs["currentTool"] = toolName
	}
	if repo != "" {
		tileArgs["repo"] = repo
	}
	if branch != "" {
		tileArgs["branch"] = branch
	}
	if model != "" {
		tileArgs["model"] = model
	}
	if p, ok := numberField(payload, "progress"); ok {
		tileArgs["progress"] = int(p)
	} else {
		switch state {
		case "done":
			tileArgs["progress"] = 100
		case "running":
			tileArgs["progress"] = 50
		}
	}
	if tok, ok := numberField(payload, "tokensUsed", "tokens_used"); ok && tok >= 0 {
		tileArgs["tokensUsed"] = int64(tok)
	}
	if cost, ok := numberField(payload, "costUsd", "cost_usd"); ok && cost >= 0 {
		tileArgs["costUsd"] = cost
	}

	stepLabel := firstString(payload, "step", "label")
	if stepLabel == "" {
		if toolName != "" && eventName != "" {
			stepLabel = eventName + " // " + toolName
		} else if toolName != "" {
			stepLabel = toolName
		} else if eventName != "" {
			stepLabel = eventName
		}
	}
	if stepLabel != "" {
		stepStatus := deriveStepStatus(eventName, state)
		stepArgs = map[string]any{
			"tileId": tileID,
			"label":  stepLabel,
			"status": stepStatus,
		}
	}

	return tileArgs, stepArgs
}

func deriveAgentState(eventName, notifType, msg string) string {
	ev := strings.ToLower(strings.TrimSpace(eventName))
	nt := strings.ToLower(strings.TrimSpace(notifType))
	m := strings.ToLower(strings.TrimSpace(msg))

	switch ev {
	case "pretooluse", "beforetool", "posttooluse", "aftertool":
		return "running"
	case "stop", "sessionend", "agent-turn-complete":
		return "done"
	case "notification":
		if strings.Contains(nt, "permission") || strings.Contains(nt, "approval") || strings.Contains(nt, "idle") ||
			strings.Contains(m, "approval") || strings.Contains(m, "permission") || strings.Contains(m, "waiting") {
			return "blocked"
		}
		return "running"
	case "error":
		return "error"
	default:
		if strings.Contains(ev, "error") || strings.Contains(ev, "fail") {
			return "error"
		}
		return "running"
	}
}

func deriveStepStatus(eventName, tileState string) string {
	switch strings.ToLower(strings.TrimSpace(eventName)) {
	case "pretooluse", "beforetool":
		return "running"
	case "posttooluse", "aftertool", "stop", "sessionend", "agent-turn-complete":
		return "done"
	}
	switch tileState {
	case "error":
		return "error"
	case "done":
		return "done"
	case "running":
		return "running"
	default:
		return "info"
	}
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func numberField(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			return v, true
		case int:
			return float64(v), true
		case int64:
			return float64(v), true
		}
	}
	return 0, false
}

func callMCPTool(ctx context.Context, client *http.Client, baseURL, secret, toolName string, args map[string]any, reqID int) error {
	bodyBytes, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      reqID,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      toolName,
			"arguments": args,
		},
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/mcp", bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(security.LaunchSecretHeader, secret)

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	var rpcResp struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Result *struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(respBody, &rpcResp); err == nil {
		if rpcResp.Error != nil {
			return fmt.Errorf("mcp error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
		}
		if rpcResp.Result != nil && rpcResp.Result.IsError {
			return fmt.Errorf("mcp tool %s returned error: %s", toolName, strings.TrimSpace(string(respBody)))
		}
	}
	return nil
}
