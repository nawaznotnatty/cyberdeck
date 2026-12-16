package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberdeck/internal/infra/security"
	"cyberdeck/internal/infra/store"
)

func findCheck(checks []doctorCheck, name string) (*doctorCheck, bool) {
	for i := range checks {
		if checks[i].Name == name {
			return &checks[i], true
		}
	}
	return nil, false
}

func TestResolveBinds(t *testing.T) {
	defaults := store.DefaultConfig()

	tests := []struct {
		name     string
		cliPub   string
		cliAdmin string
		cfg      store.Config
		wantPub  string
		wantAdm  string
	}{
		{
			name:     "cli flags override everything",
			cliPub:   "1.2.3.4:9000",
			cliAdmin: "127.0.0.1:9001",
			cfg:      store.Config{},
			wantPub:  "1.2.3.4:9000",
			wantAdm:  "127.0.0.1:9001",
		},
		{
			name:    "config fills when cli empty",
			cfg:     store.Config{PublicBind: "8.8.8.8:443", AdminBind: "127.0.0.1:444"},
			wantPub: "8.8.8.8:443",
			wantAdm: "127.0.0.1:444",
		},
		{
			name:    "defaults when all empty",
			cfg:     store.Config{},
			wantPub: defaults.PublicBind,
			wantAdm: defaults.AdminBind,
		},
		{
			name:     "cli public with config admin",
			cliPub:   "5.6.7.8:4433",
			cliAdmin: "",
			cfg:      store.Config{AdminBind: "127.0.0.1:4444"},
			wantPub:  "5.6.7.8:4433",
			wantAdm:  "127.0.0.1:4444",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotPub, gotAdm := resolveBinds(tt.cliPub, tt.cliAdmin, tt.cfg)
			if gotPub != tt.wantPub || gotAdm != tt.wantAdm {
				t.Fatalf("resolveBinds(%q, %q, %+v) = (%q, %q), want (%q, %q)",
					tt.cliPub, tt.cliAdmin, tt.cfg, gotPub, gotAdm, tt.wantPub, tt.wantAdm)
			}
		})
	}
}

func TestRequireLoopbackAdminBind(t *testing.T) {
	tests := []struct {
		bind    string
		wantErr bool
	}{
		{"127.0.0.1:8444", false},
		{"localhost:8444", false},
		{"[::1]:8444", false},
		{"0.0.0.0:8444", true},
		{"8.8.8.8:8444", true},
	}

	for _, tt := range tests {
		err := requireLoopbackAdminBind(tt.bind)
		if (err != nil) != tt.wantErr {
			t.Errorf("requireLoopbackAdminBind(%q) error = %v, wantErr %v", tt.bind, err, tt.wantErr)
		}
	}
}

func TestLoadConfigFileMerge(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	full := filepath.Join(dir, "override.json")
	fullJSON := `{"deck_name":"TestDeck","safe_mode":true,"public_bind":"127.0.0.1:8443","admin_bind":"127.0.0.1:8444"}`
	if err := os.WriteFile(full, []byte(fullJSON), 0o600); err != nil {
		t.Fatalf("write full override: %v", err)
	}
	if err := applyConfigFile(full, st); err != nil {
		t.Fatalf("applyConfigFile(full): %v", err)
	}
	got := st.Config()
	if got.DeckName != "TestDeck" || !got.SafeMode ||
		got.PublicBind != "127.0.0.1:8443" || got.AdminBind != "127.0.0.1:8444" {
		t.Fatalf("after full merge, config = %+v, want all four overrides applied", got)
	}

	// A partial override must preserve previously-set fields for keys it omits.
	partial := filepath.Join(dir, "partial.json")
	if err := os.WriteFile(partial, []byte(`{"deck_name":"Solo"}`), 0o600); err != nil {
		t.Fatalf("write partial override: %v", err)
	}
	if err := applyConfigFile(partial, st); err != nil {
		t.Fatalf("applyConfigFile(partial): %v", err)
	}
	got = st.Config()
	if got.DeckName != "Solo" {
		t.Fatalf("after partial merge, DeckName = %q, want %q", got.DeckName, "Solo")
	}
	if !got.SafeMode {
		t.Fatalf("partial merge clobbered SafeMode = %v, want preserved true", got.SafeMode)
	}
	if got.PublicBind != "127.0.0.1:8443" {
		t.Fatalf("partial merge clobbered PublicBind = %q, want preserved", got.PublicBind)
	}
}

func TestLoadConfigFileMissing(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	missing := filepath.Join(dir, "does-not-exist.json")
	if err := applyConfigFile(missing, st); err == nil {
		t.Fatalf("applyConfigFile(missing %s) = nil error, want error", missing)
	}
}

func TestRunDoctorChecks(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "test")

	dir := t.TempDir()
	// The real state directory is created 0700 by store.Open; t.TempDir() is
	// not, so mirror the production mode here.
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod state dir: %v", err)
	}
	cfg := store.DefaultConfig()
	cfg.PublicBind = "127.0.0.1:0"
	cfg.AdminBind = "127.0.0.1:0"

	// Fresh dir: the two secret-file permission checks fail (files missing),
	// because they run before the identity self-creation check.
	fresh := runDoctorChecks(dir, cfg)
	ls, ok := findCheck(fresh, "Secret File Permissions (launch.secret)")
	if !ok || ls.OK {
		t.Fatalf("fresh launch.secret check = %+v (present=%v), want FAIL (missing)", ls, ok)
	}
	hk, ok := findCheck(fresh, "Secret File Permissions (host.key)")
	if !ok || hk.OK {
		t.Fatalf("fresh host.key check = %+v (present=%v), want FAIL (missing)", hk, ok)
	}

	// Create the files via the real security helpers, then re-run.
	if _, _, err := security.SaveLaunchSecret(dir); err != nil {
		t.Fatalf("SaveLaunchSecret: %v", err)
	}
	if _, err := security.LoadOrCreateIdentity(dir); err != nil {
		t.Fatalf("LoadOrCreateIdentity: %v", err)
	}

	after := runDoctorChecks(dir, cfg)
	for _, name := range []string{
		"Secret File Permissions (launch.secret)",
		"Secret File Permissions (host.key)",
		"State Directory Permissions",
		"Host Identity",
	} {
		c, ok := findCheck(after, name)
		if !ok {
			t.Fatalf("check %q not present in results: %+v", name, after)
		}
		if !c.OK {
			t.Errorf("after file creation, %q = FAIL (%s), want OK", name, c.Detail)
		}
	}
}

func TestLoadPlugins(t *testing.T) {
	t.Run("missing plugins dir", func(t *testing.T) {
		plugins, err := loadPlugins(t.TempDir())
		if err != nil {
			t.Fatalf("loadPlugins(missing dir) error = %v, want nil", err)
		}
		if len(plugins) != 0 {
			t.Fatalf("loadPlugins(missing dir) = %d plugins, want 0", len(plugins))
		}
	})

	t.Run("sorted valid manifests", func(t *testing.T) {
		dir := t.TempDir()
		pluginsRoot := filepath.Join(dir, "plugins")
		if err := os.MkdirAll(pluginsRoot, 0o755); err != nil {
			t.Fatalf("mkdir plugins: %v", err)
		}

		// A stray non-directory entry and a manifest-less directory are skipped.
		if err := os.WriteFile(filepath.Join(pluginsRoot, "stray.txt"), []byte("not a dir"), 0o600); err != nil {
			t.Fatalf("write stray entry: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(pluginsRoot, "empty"), 0o755); err != nil {
			t.Fatalf("mkdir manifest-less plugin dir: %v", err)
		}

		writeManifest := func(name, body string) {
			p := filepath.Join(pluginsRoot, name)
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", name, err)
			}
			if err := os.WriteFile(filepath.Join(p, "manifest.json"), []byte(body), 0o600); err != nil {
				t.Fatalf("write manifest %s: %v", name, err)
			}
		}
		writeManifest("zeta", `{"name":"zeta","version":"3.0","scopes":["terminal:pty","audio:write"]}`)
		writeManifest("alpha", `{"name":"alpha","version":"1.0"}`)

		plugins, err := loadPlugins(dir)
		if err != nil {
			t.Fatalf("loadPlugins error = %v", err)
		}
		if len(plugins) != 2 {
			t.Fatalf("loadPlugins = %d plugins, want 2", len(plugins))
		}
		if plugins[0].Name != "alpha" || plugins[0].Version != "1.0" || len(plugins[0].Scopes) != 0 {
			t.Errorf("plugins[0] = %+v, want alpha 1.0 with no scopes", plugins[0])
		}
		if plugins[1].Name != "zeta" || plugins[1].Version != "3.0" || len(plugins[1].Scopes) != 2 {
			t.Errorf("plugins[1] = %+v, want zeta 3.0 with two scopes", plugins[1])
		}
	})

	t.Run("malformed manifest", func(t *testing.T) {
		dir := t.TempDir()
		badDir := filepath.Join(dir, "plugins", "broken")
		if err := os.MkdirAll(badDir, 0o755); err != nil {
			t.Fatalf("mkdir broken plugin dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(badDir, "manifest.json"), []byte(`{"name": oops`), 0o600); err != nil {
			t.Fatalf("write malformed manifest: %v", err)
		}
		_, err := loadPlugins(dir)
		if err == nil {
			t.Fatal("loadPlugins(malformed manifest) error = nil, want error")
		}
		if !strings.Contains(err.Error(), "broken") {
			t.Errorf("loadPlugins error = %q, want it to name the offending manifest", err.Error())
		}
	})
}
