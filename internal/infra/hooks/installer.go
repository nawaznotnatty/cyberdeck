package hooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
)

const (
	// AgentClaude identifies Anthropic Claude Code CLI hooks (~/.claude/settings.json).
	AgentClaude = "claude"
	// AgentCodex identifies OpenAI Codex CLI hooks (~/.codex/config.toml).
	AgentCodex = "codex"
	// AgentGemini identifies Google Gemini CLI hooks (~/.gemini/settings.json).
	AgentGemini = "gemini"

	defaultAdminAddr = "127.0.0.1:9444"
	tomlFenceStart   = "# >>> cyberdeck-hooks start >>>"
	tomlFenceEnd     = "# <<< cyberdeck-hooks end <<<"
)

// Options configures idempotent hook installation, uninstallation, or dry-run preview.
type Options struct {
	Agent     string
	TargetDir string
	ConfigDir string
	AdminAddr string
	ExePath   string
	DryRun    bool
}

// Result describes the outcome of Install, Uninstall, or DryRun.
type Result struct {
	Agent      string `json:"agent"`
	ConfigPath string `json:"configPath"`
	Action     string `json:"action"`
	Changed    bool   `json:"changed"`
	DryRun     bool   `json:"dryRun"`
	Command    string `json:"command,omitempty"`
	Content    string `json:"content,omitempty"`
}

// SupportedAgents returns the canonical supported CLI agent names.
func SupportedAgents() []string {
	return []string{AgentClaude, AgentCodex, AgentGemini}
}

// IsSupportedAgent reports whether agent is a recognized hook target.
func IsSupportedAgent(agent string) bool {
	switch normalizeAgent(agent) {
	case AgentClaude, AgentCodex, AgentGemini:
		return true
	default:
		return false
	}
}

// DryRun previews Install without modifying any files on disk.
func DryRun(opts Options) (Result, error) {
	opts.DryRun = true
	return Install(opts)
}

// Install idempotently wires Cyberdeck lifecycle hooks for the requested agent.
// Generated configs invoke `<exePath> hook-event --agent <agent> --config <dir> --bind-admin <addr>`
// and never embed launch.secret or any other secret material.
func Install(opts Options) (Result, error) {
	norm, err := normalizeOptions(opts)
	if err != nil {
		return Result{}, err
	}

	cfgPath, err := resolveConfigPath(norm.Agent, norm.TargetDir)
	if err != nil {
		return Result{}, err
	}

	args := hookArgs(norm.Agent, norm.ConfigDir, norm.AdminAddr)
	cmd := buildShellCommand(norm.ExePath, args)

	existing, existed, err := readExisting(cfgPath)
	if err != nil {
		return Result{}, err
	}

	var next []byte
	switch norm.Agent {
	case AgentClaude:
		next, err = installJSONHooks(existing, existed, norm.Agent, cmd, []jsonHookEvent{
			{Name: "PreToolUse", Matcher: "*"},
			{Name: "PostToolUse", Matcher: "*"},
			{Name: "Notification"},
			{Name: "Stop"},
		})
	case AgentGemini:
		next, err = installJSONHooks(existing, existed, norm.Agent, cmd, []jsonHookEvent{
			{Name: "BeforeTool", Matcher: "*"},
			{Name: "AfterTool", Matcher: "*"},
			{Name: "Notification"},
			{Name: "SessionEnd"},
		})
	case AgentCodex:
		next, err = installCodexTOML(existing, existed, norm.ExePath, args)
	}
	if err != nil {
		return Result{}, err
	}

	changed := !existed || !bytes.Equal(existing, next)
	if changed && !norm.DryRun {
		if err := fsutil.WriteFileAtomic(cfgPath, next, 0o600); err != nil {
			return Result{}, fmt.Errorf("write %s hook config: %w", norm.Agent, err)
		}
	}

	return Result{
		Agent:      norm.Agent,
		ConfigPath: cfgPath,
		Action:     "install",
		Changed:    changed,
		DryRun:     norm.DryRun,
		Command:    cmd,
		Content:    string(next),
	}, nil
}

// Uninstall idempotently removes Cyberdeck lifecycle hooks for the requested agent
// while preserving unrelated user configuration.
func Uninstall(opts Options) (Result, error) {
	norm, err := normalizeOptions(opts)
	if err != nil {
		return Result{}, err
	}

	cfgPath, err := resolveConfigPath(norm.Agent, norm.TargetDir)
	if err != nil {
		return Result{}, err
	}

	existing, existed, err := readExisting(cfgPath)
	if err != nil {
		return Result{}, err
	}
	if !existed {
		return Result{
			Agent:      norm.Agent,
			ConfigPath: cfgPath,
			Action:     "uninstall",
			Changed:    false,
			DryRun:     norm.DryRun,
		}, nil
	}

	var next []byte
	switch norm.Agent {
	case AgentClaude:
		next, err = uninstallJSONHooks(existing, norm.Agent, []string{"PreToolUse", "PostToolUse", "Notification", "Stop"})
	case AgentGemini:
		next, err = uninstallJSONHooks(existing, norm.Agent, []string{"BeforeTool", "AfterTool", "Notification", "SessionEnd"})
	case AgentCodex:
		next, err = uninstallCodexTOML(existing)
	}
	if err != nil {
		return Result{}, err
	}

	changed := !bytes.Equal(existing, next)
	if changed && !norm.DryRun {
		if err := fsutil.WriteFileAtomic(cfgPath, next, 0o600); err != nil {
			return Result{}, fmt.Errorf("write %s hook config: %w", norm.Agent, err)
		}
	}

	return Result{
		Agent:      norm.Agent,
		ConfigPath: cfgPath,
		Action:     "uninstall",
		Changed:    changed,
		DryRun:     norm.DryRun,
		Content:    string(next),
	}, nil
}

func normalizeAgent(agent string) string {
	return strings.ToLower(strings.TrimSpace(agent))
}

func normalizeOptions(opts Options) (Options, error) {
	opts.Agent = normalizeAgent(opts.Agent)
	if !IsSupportedAgent(opts.Agent) {
		return Options{}, fmt.Errorf("unsupported agent %q (supported: claude, codex, gemini)", opts.Agent)
	}
	opts.TargetDir = strings.TrimSpace(opts.TargetDir)
	opts.ConfigDir = strings.TrimSpace(opts.ConfigDir)
	if opts.ConfigDir == "" {
		if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
			opts.ConfigDir = filepath.Join(cfg, "cyberdeck")
		} else {
			opts.ConfigDir = ".cyberdeck"
		}
	}
	if strings.ContainsRune(opts.ConfigDir, '\x00') || strings.ContainsRune(opts.TargetDir, '\x00') {
		return Options{}, errors.New("path contains NUL byte")
	}
	opts.AdminAddr = strings.TrimSpace(opts.AdminAddr)
	if opts.AdminAddr == "" {
		opts.AdminAddr = defaultAdminAddr
	}
	if strings.ContainsAny(opts.AdminAddr, "\r\n\x00") {
		return Options{}, errors.New("invalid bind-admin address")
	}
	opts.ExePath = strings.TrimSpace(opts.ExePath)
	if opts.ExePath == "" {
		if exe, err := os.Executable(); err == nil && exe != "" {
			opts.ExePath = exe
		} else {
			opts.ExePath = "cyberdeck"
		}
	}
	if strings.ContainsRune(opts.ExePath, '\x00') {
		return Options{}, errors.New("exePath contains NUL byte")
	}
	return opts, nil
}

func resolveConfigPath(agent, targetDir string) (string, error) {
	var subdir, file string
	switch agent {
	case AgentClaude:
		subdir, file = ".claude", "settings.json"
	case AgentGemini:
		subdir, file = ".gemini", "settings.json"
	case AgentCodex:
		subdir, file = ".codex", "config.toml"
	default:
		return "", fmt.Errorf("unsupported agent %q", agent)
	}
	if targetDir == "" {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", fmt.Errorf("resolve home dir for %s hooks: %w", agent, err)
		}
		targetDir = filepath.Join(home, subdir)
	}
	return filepath.Join(targetDir, file), nil
}

func hookArgs(agent, configDir, adminAddr string) []string {
	return []string{
		"hook-event",
		"--agent", agent,
		"--config", configDir,
		"--bind-admin", adminAddr,
	}
}

func buildShellCommand(exePath string, args []string) string {
	parts := make([]string, 0, 1+len(args))
	parts = append(parts, quoteShellArg(exePath))
	for _, a := range args {
		parts = append(parts, quoteShellArg(a))
	}
	return strings.Join(parts, " ")
}

func quoteShellArg(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n\r\"'\\$`!*?()[]{}<>|;&~") {
		return s
	}
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func readExisting(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

type jsonHookEvent struct {
	Name    string
	Matcher string
}

func installJSONHooks(existing []byte, existed bool, agent, cmd string, events []jsonHookEvent) ([]byte, error) {
	root := map[string]any{}
	if existed && len(bytes.TrimSpace(existing)) > 0 {
		if err := json.Unmarshal(existing, &root); err != nil {
			return nil, fmt.Errorf("parse existing %s settings.json: %w", agent, err)
		}
		if root == nil {
			root = map[string]any{}
		}
	}

	hooksObj, ok := root["hooks"].(map[string]any)
	if !ok || hooksObj == nil {
		hooksObj = map[string]any{}
	}

	for _, ev := range events {
		filtered := filterCyberdeckJSONEntries(hooksObj[ev.Name], agent)
		entry := map[string]any{
			"hooks": []any{
				map[string]any{
					"type":    "command",
					"command": cmd,
				},
			},
		}
		if ev.Matcher != "" {
			entry["matcher"] = ev.Matcher
		}
		filtered = append(filtered, entry)
		hooksObj[ev.Name] = filtered
	}

	root["hooks"] = hooksObj
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func uninstallJSONHooks(existing []byte, agent string, events []string) ([]byte, error) {
	if len(bytes.TrimSpace(existing)) == 0 {
		return existing, nil
	}
	root := map[string]any{}
	if err := json.Unmarshal(existing, &root); err != nil {
		return nil, fmt.Errorf("parse existing %s settings.json: %w", agent, err)
	}
	hooksObj, ok := root["hooks"].(map[string]any)
	if !ok || hooksObj == nil {
		return existing, nil
	}

	modified := false
	for _, ev := range events {
		rawList, exists := hooksObj[ev]
		if !exists {
			continue
		}
		origSlice, _ := rawList.([]any)
		filtered := filterCyberdeckJSONEntries(rawList, agent)
		if len(filtered) != len(origSlice) {
			modified = true
		}
		if len(filtered) == 0 {
			delete(hooksObj, ev)
		} else {
			hooksObj[ev] = filtered
		}
	}
	if !modified {
		return existing, nil
	}
	if len(hooksObj) == 0 {
		delete(root, "hooks")
	} else {
		root["hooks"] = hooksObj
	}
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func filterCyberdeckJSONEntries(raw any, agent string) []any {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil
	}
	out := make([]any, 0, len(list))
	for _, item := range list {
		if isCyberdeckJSONEntry(item, agent) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func isCyberdeckJSONEntry(item any, agent string) bool {
	m, ok := item.(map[string]any)
	if !ok {
		return false
	}
	inner, ok := m["hooks"].([]any)
	if !ok || len(inner) == 0 {
		return false
	}
	for _, h := range inner {
		hm, ok := h.(map[string]any)
		if !ok {
			continue
		}
		cmd, _ := hm["command"].(string)
		if strings.Contains(cmd, "hook-event") && strings.Contains(cmd, "--agent") && strings.Contains(cmd, agent) {
			return true
		}
	}
	return false
}

func installCodexTOML(existing []byte, existed bool, exePath string, args []string) ([]byte, error) {
	argv := make([]string, 0, 1+len(args))
	argv = append(argv, exePath)
	argv = append(argv, args...)

	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = quoteTOMLString(a)
	}
	block := tomlFenceStart + "\n" +
		"notify = [" + strings.Join(quoted, ", ") + "]\n" +
		tomlFenceEnd

	if !existed || len(bytes.TrimSpace(existing)) == 0 {
		return []byte(block + "\n"), nil
	}

	text := strings.ReplaceAll(string(existing), "\r\n", "\n")
	startCount := strings.Count(text, tomlFenceStart)
	endCount := strings.Count(text, tomlFenceEnd)
	if startCount != endCount || startCount > 1 {
		return nil, errors.New("codex config.toml contains unmatched or duplicate cyberdeck-hooks fence markers; repair it before installing")
	}
	if startCount == 1 {
		startIdx := strings.Index(text, tomlFenceStart)
		if strings.Index(text[startIdx:], tomlFenceEnd) < 0 {
			return nil, errors.New("codex config.toml contains unmatched cyberdeck-hooks fence markers; repair it before installing")
		}
	}
	if hasUnfencedTopLevelNotify(text) {
		return nil, errors.New("codex config.toml already defines a top-level notify key outside the cyberdeck-hooks block; remove or merge it before installing cyberdeck hooks")
	}
	if replaced, ok := replaceTOMLFencedBlock(text, block); ok {
		return []byte(replaced), nil
	}

	// Insert before the first [table] section outside multiline strings so `notify` remains top-level.
	lines := strings.Split(text, "\n")
	insertIdx := len(lines)
	mlDelim := ""
	for i, line := range lines {
		var isTable bool
		isTable, mlDelim = tomlScanLine(line, mlDelim)
		if isTable {
			insertIdx = i
			break
		}
	}

	var out []string
	out = append(out, lines[:insertIdx]...)
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	if len(out) > 0 {
		out = append(out, "")
	}
	out = append(out, block)
	rest := lines[insertIdx:]
	for len(rest) > 0 && strings.TrimSpace(rest[0]) == "" {
		rest = rest[1:]
	}
	if len(rest) > 0 {
		out = append(out, "")
		out = append(out, rest...)
	}
	joined := strings.Join(out, "\n")
	if !strings.HasSuffix(joined, "\n") {
		joined += "\n"
	}
	return []byte(joined), nil
}

func uninstallCodexTOML(existing []byte) ([]byte, error) {
	text := strings.ReplaceAll(string(existing), "\r\n", "\n")
	startIdx := strings.Index(text, tomlFenceStart)
	if startIdx < 0 {
		return existing, nil
	}
	endRel := strings.Index(text[startIdx:], tomlFenceEnd)
	if endRel < 0 {
		return existing, nil
	}
	endIdx := startIdx + endRel + len(tomlFenceEnd)
	if endIdx < len(text) && text[endIdx] == '\n' {
		endIdx++
	}
	before := strings.TrimRight(text[:startIdx], "\n")
	after := strings.TrimLeft(text[endIdx:], "\n")
	var combined string
	switch {
	case before == "" && after == "":
		combined = ""
	case before == "":
		combined = after
	case after == "":
		combined = before + "\n"
	default:
		combined = before + "\n\n" + after
	}
	if combined != "" && !strings.HasSuffix(combined, "\n") {
		combined += "\n"
	}
	return []byte(combined), nil
}

var codexTopLevelNotifyPattern = regexp.MustCompile(`^\s*notify\s*=`)

func hasUnfencedTopLevelNotify(text string) bool {
	stripped := text
	if startIdx := strings.Index(stripped, tomlFenceStart); startIdx >= 0 {
		if endRel := strings.Index(stripped[startIdx:], tomlFenceEnd); endRel >= 0 {
			endIdx := startIdx + endRel + len(tomlFenceEnd)
			stripped = stripped[:startIdx] + stripped[endIdx:]
		}
	}
	mlDelim := ""
	for _, line := range strings.Split(stripped, "\n") {
		if mlDelim == "" {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			if strings.HasPrefix(trimmed, "[") {
				break
			}
			if codexTopLevelNotifyPattern.MatchString(line) {
				return true
			}
		}
		_, mlDelim = tomlScanLine(line, mlDelim)
	}
	return false
}

// tomlScanLine tracks multiline basic (""") and literal (”') TOML strings across lines.
// It returns startsWithTable=true only when line starts a [table] header outside a multiline string.
func tomlScanLine(line, mlDelim string) (startsWithTable bool, nextML string) {
	nextML = mlDelim
	if nextML == "" {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			return false, ""
		}
		if strings.HasPrefix(trimmed, "[") {
			return true, ""
		}
	}
	for i := 0; i < len(line); {
		if nextML != "" {
			if nextML == `"""` && line[i] == '\\' {
				i += 2
				continue
			}
			if strings.HasPrefix(line[i:], nextML) {
				i += len(nextML)
				nextML = ""
				continue
			}
			i++
			continue
		}
		ch := line[i]
		if ch == '#' {
			break
		}
		if strings.HasPrefix(line[i:], `"""`) {
			nextML = `"""`
			i += 3
			continue
		}
		if strings.HasPrefix(line[i:], `'''`) {
			nextML = `'''`
			i += 3
			continue
		}
		if ch == '"' {
			i++
			for i < len(line) {
				if line[i] == '\\' {
					i += 2
					continue
				}
				if line[i] == '"' {
					i++
					break
				}
				i++
			}
			continue
		}
		if ch == '\'' {
			i++
			for i < len(line) && line[i] != '\'' {
				i++
			}
			if i < len(line) {
				i++
			}
			continue
		}
		i++
	}
	return false, nextML
}

func replaceTOMLFencedBlock(text, block string) (string, bool) {
	startIdx := strings.Index(text, tomlFenceStart)
	if startIdx < 0 {
		return text, false
	}
	endRel := strings.Index(text[startIdx:], tomlFenceEnd)
	if endRel < 0 {
		return text, false
	}
	endIdx := startIdx + endRel + len(tomlFenceEnd)
	res := text[:startIdx] + block + text[endIdx:]
	if !strings.HasSuffix(res, "\n") {
		res += "\n"
	}
	return res, true
}

func quoteTOMLString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
