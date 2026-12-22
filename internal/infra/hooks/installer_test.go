package hooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInstallDryRunAndUninstallIdempotency(t *testing.T) {
	t.Parallel()

	const sentinelSecret = "super-secret-launch-token-do-not-embed-999"

	for _, agent := range SupportedAgents() {
		agent := agent
		t.Run(agent, func(t *testing.T) {
			t.Parallel()
			targetDir := t.TempDir()
			cfgDir := filepath.Join(t.TempDir(), "cyberdeck state")
			if err := os.MkdirAll(cfgDir, 0o700); err != nil {
				t.Fatalf("mkdir cfgDir: %v", err)
			}
			// Create a real launch.secret in cfgDir and ensure installer NEVER embeds it.
			if err := os.WriteFile(filepath.Join(cfgDir, "launch.secret"), []byte(sentinelSecret+"\n"), 0o600); err != nil {
				t.Fatalf("write launch.secret: %v", err)
			}

			opts := Options{
				Agent:     agent,
				TargetDir: targetDir,
				ConfigDir: cfgDir,
				AdminAddr: "127.0.0.1:9444",
				ExePath:   "/usr/local/bin/cyberdeck",
			}

			// 1. DryRun previews without creating files.
			dry, err := DryRun(opts)
			if err != nil {
				t.Fatalf("DryRun(%s): %v", agent, err)
			}
			if !dry.DryRun || !dry.Changed || dry.Content == "" {
				t.Fatalf("unexpected DryRun result: %+v", dry)
			}
			if _, err := os.Stat(dry.ConfigPath); !os.IsNotExist(err) {
				t.Fatalf("DryRun created file on disk: %s", dry.ConfigPath)
			}
			if strings.Contains(dry.Content, sentinelSecret) || strings.Contains(dry.Content, "launch.secret") {
				t.Fatalf("DryRun content leaked secret reference:\n%s", dry.Content)
			}

			// 2. First Install writes config atomically with mode 0600 and no leftovers.
			res1, err := Install(opts)
			if err != nil {
				t.Fatalf("Install #1(%s): %v", agent, err)
			}
			if !res1.Changed || res1.DryRun {
				t.Fatalf("expected Install #1 Changed=true DryRun=false, got %+v", res1)
			}
			raw1, err := os.ReadFile(res1.ConfigPath)
			if err != nil {
				t.Fatalf("read installed config: %v", err)
			}
			if strings.Contains(string(raw1), sentinelSecret) || strings.Contains(string(raw1), "launch.secret") {
				t.Fatalf("installed config leaked launch.secret:\n%s", raw1)
			}
			if !strings.Contains(string(raw1), "hook-event") || !strings.Contains(string(raw1), agent) || !strings.Contains(string(raw1), "127.0.0.1:9444") {
				t.Fatalf("installed config missing expected hook-event args:\n%s", raw1)
			}
			if runtime.GOOS != "windows" {
				info, err := os.Stat(res1.ConfigPath)
				if err != nil {
					t.Fatalf("stat config: %v", err)
				}
				if info.Mode().Perm() != 0o600 {
					t.Fatalf("expected mode 0600, got %04o", info.Mode().Perm())
				}
			}
			entries, _ := os.ReadDir(targetDir)
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".cyberdeck-tmp-") {
					t.Fatalf("leftover temp file found: %s", e.Name())
				}
			}

			// 3. Second Install is strictly idempotent (Changed=false, identical bytes).
			res2, err := Install(opts)
			if err != nil {
				t.Fatalf("Install #2(%s): %v", agent, err)
			}
			if res2.Changed {
				t.Fatalf("expected Install #2 idempotent (Changed=false), got Changed=true")
			}
			raw2, _ := os.ReadFile(res2.ConfigPath)
			if string(raw2) != string(raw1) {
				t.Fatalf("Install #2 mutated config bytes")
			}

			// 4. Uninstall removes Cyberdeck hooks cleanly.
			un1, err := Uninstall(opts)
			if err != nil {
				t.Fatalf("Uninstall #1(%s): %v", agent, err)
			}
			if !un1.Changed {
				t.Fatalf("expected Uninstall #1 Changed=true")
			}
			rawAfter, _ := os.ReadFile(un1.ConfigPath)
			if strings.Contains(string(rawAfter), "hook-event") {
				t.Fatalf("hook-event still present after Uninstall:\n%s", rawAfter)
			}

			// 5. Second Uninstall is strictly idempotent.
			un2, err := Uninstall(opts)
			if err != nil {
				t.Fatalf("Uninstall #2(%s): %v", agent, err)
			}
			if un2.Changed {
				t.Fatalf("expected Uninstall #2 idempotent (Changed=false)")
			}
		})
	}
}

func TestInstallPreservesExistingUserConfig(t *testing.T) {
	t.Parallel()

	// Claude / Gemini JSON preservation.
	for _, agent := range []string{AgentClaude, AgentGemini} {
		agent := agent
		t.Run("preserve_json_"+agent, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			initial := `{
  "theme": "dark",
  "hooks": {
    "Notification": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "echo user-hook"
          }
        ]
      }
    ]
  }
}
`
			cfgPath := filepath.Join(dir, "settings.json")
			if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
				t.Fatalf("write initial settings.json: %v", err)
			}

			opts := Options{
				Agent:     agent,
				TargetDir: dir,
				ConfigDir: "/tmp/cd-cfg",
				AdminAddr: "127.0.0.1:9444",
				ExePath:   "/opt/cyberdeck",
			}
			if _, err := Install(opts); err != nil {
				t.Fatalf("Install: %v", err)
			}
			raw, _ := os.ReadFile(cfgPath)
			var parsed map[string]any
			if err := json.Unmarshal(raw, &parsed); err != nil {
				t.Fatalf("unmarshal installed JSON: %v", err)
			}
			if parsed["theme"] != "dark" {
				t.Fatalf("lost existing top-level key: %v", parsed)
			}
			hooksMap, _ := parsed["hooks"].(map[string]any)
			notifs, _ := hooksMap["Notification"].([]any)
			if len(notifs) != 2 {
				t.Fatalf("expected user hook + cyberdeck hook (2), got %d: %s", len(notifs), raw)
			}

			if _, err := Uninstall(opts); err != nil {
				t.Fatalf("Uninstall: %v", err)
			}
			rawAfter, _ := os.ReadFile(cfgPath)
			if !strings.Contains(string(rawAfter), "echo user-hook") {
				t.Fatalf("user hook deleted during Uninstall:\n%s", rawAfter)
			}
			if strings.Contains(string(rawAfter), "hook-event") {
				t.Fatalf("cyberdeck hook remained after Uninstall:\n%s", rawAfter)
			}
		})
	}

	// Codex TOML preservation (inserts top-level notify before [table] headers).
	t.Run("preserve_codex_toml", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		initial := "model = \"o3\"\n\n[mcp_servers.demo]\ncommand = \"demo-mcp\"\n"
		cfgPath := filepath.Join(dir, "config.toml")
		if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
			t.Fatalf("write initial config.toml: %v", err)
		}

		opts := Options{
			Agent:     AgentCodex,
			TargetDir: dir,
			ConfigDir: "/tmp/cd cfg",
			AdminAddr: "127.0.0.1:9444",
			ExePath:   "/opt/cyberdeck",
		}
		res, err := Install(opts)
		if err != nil {
			t.Fatalf("Install codex: %v", err)
		}
		notifyIdx := strings.Index(res.Content, "notify = ")
		tableIdx := strings.Index(res.Content, "[mcp_servers.demo]")
		if notifyIdx < 0 || tableIdx < 0 || notifyIdx > tableIdx {
			t.Fatalf("expected top-level notify before [mcp_servers.demo] table:\n%s", res.Content)
		}
		if !strings.Contains(res.Content, `model = "o3"`) || !strings.Contains(res.Content, `command = "demo-mcp"`) {
			t.Fatalf("lost existing TOML settings:\n%s", res.Content)
		}

		if _, err := Uninstall(opts); err != nil {
			t.Fatalf("Uninstall codex: %v", err)
		}
		rawAfter, _ := os.ReadFile(cfgPath)
		if string(rawAfter) != initial {
			t.Fatalf("expected exact original config.toml after Uninstall:\ngot:\n%s\nwant:\n%s", rawAfter, initial)
		}
	})
}

func TestInstallValidationErrors(t *testing.T) {
	t.Parallel()
	if _, err := Install(Options{Agent: "unknown-agent", TargetDir: t.TempDir()}); err == nil {
		t.Fatal("expected unsupported agent error")
	}
	if _, err := Uninstall(Options{Agent: "unknown-agent", TargetDir: t.TempDir()}); err == nil {
		t.Fatal("expected unsupported agent error on Uninstall")
	}
	// Uninstall on nonexistent file is a clean no-op.
	res, err := Uninstall(Options{Agent: AgentClaude, TargetDir: t.TempDir()})
	if err != nil || res.Changed {
		t.Fatalf("expected Uninstall on missing file to succeed with Changed=false, got res=%+v err=%v", res, err)
	}
}

func TestInstallCodexDuplicateNotifyGuard(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		initial string
		wantErr bool
	}{
		{
			name:    "unfenced_top_level_notify_rejected",
			initial: "model = \"o3\"\nnotify = [\"echo\", \"user\"]\n\n[mcp_servers.demo]\ncommand = \"demo\"\n",
			wantErr: true,
		},
		{
			name:    "unfenced_top_level_notify_no_spaces_rejected",
			initial: "notify=[\"echo\"]\n",
			wantErr: true,
		},
		{
			name:    "commented_notify_and_table_scoped_notify_allowed",
			initial: "# notify = [\"commented\"]\nnotify_enabled = true\n\n[mcp_servers.demo]\nnotify = \"table-scoped\"\n",
			wantErr: false,
		},
		{
			name:    "unmatched_fence_start_rejected",
			initial: tomlFenceStart + "\nnotify = [\"old\"]\n",
			wantErr: true,
		},
		{
			name:    "unmatched_fence_end_rejected",
			initial: "model = \"o3\"\n" + tomlFenceEnd + "\n",
			wantErr: true,
		},
		{
			name:    "multiline_string_table_and_notify_ignored",
			initial: "prompt = \"\"\"\n[not_a_table]\nnotify = [\"fake\"]\n\"\"\"\n[real]\nk = \"v\"\n",
			wantErr: false,
		},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "config.toml")
			if err := os.WriteFile(cfgPath, []byte(tc.initial), 0o600); err != nil {
				t.Fatalf("write config.toml: %v", err)
			}

			opts := Options{
				Agent:     AgentCodex,
				TargetDir: dir,
				ConfigDir: "/tmp/cd-cfg",
				AdminAddr: "127.0.0.1:9444",
				ExePath:   "/opt/cyberdeck",
			}
			_, err := Install(opts)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected Install to reject duplicate top-level notify")
				}
				rawAfter, _ := os.ReadFile(cfgPath)
				if string(rawAfter) != tc.initial {
					t.Fatalf("config.toml mutated on rejected install:\n%s", rawAfter)
				}
				return
			}
			if err != nil {
				t.Fatalf("Install unexpectedly failed: %v", err)
			}
		})
	}
}
