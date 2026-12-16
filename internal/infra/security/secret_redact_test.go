package security

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSaveAndLoadLaunchSecret(t *testing.T) {
	dir := t.TempDir()
	secret, path, err := SaveLaunchSecret(dir)
	if err != nil {
		t.Fatalf("SaveLaunchSecret: %v", err)
	}
	if want := filepath.Join(dir, LaunchSecretFileName); path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat secret file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("file mode = %o, want 0600", perm)
	}
	if len(secret) != 43 {
		t.Fatalf("secret length = %d, want 43", len(secret))
	}

	loaded, err := LoadLaunchSecret(path)
	if err != nil {
		t.Fatalf("LoadLaunchSecret: %v", err)
	}
	if loaded != secret {
		t.Fatalf("loaded secret %q != saved secret %q", loaded, secret)
	}

	if !CheckLaunchSecret(secret, secret) {
		t.Fatal("CheckLaunchSecret should be true for identical secrets")
	}
	if CheckLaunchSecret(secret, "different-secret") {
		t.Fatal("CheckLaunchSecret should be false for different secrets")
	}
	if CheckLaunchSecret(secret, secret[:len(secret)-1]) {
		t.Fatal("CheckLaunchSecret should be false for wrong-length input")
	}
}

func TestRedactReplacesSecretsTokensPins(t *testing.T) {
	launchSecret, err := NewLaunchSecret()
	if err != nil {
		t.Fatalf("NewLaunchSecret: %v", err)
	}
	r := NewRedactor()
	r.AddSecret(launchSecret)

	token := "cd_tok_e9102abf9842a1234567890"
	pin := "849201"
	in := "secret=" + launchSecret + " token=" + token + " pin=" + pin
	out := r.Redact(in)

	if strings.Contains(out, launchSecret) {
		t.Errorf("output still contains launch secret: %q", out)
	}
	if strings.Contains(out, token) {
		t.Errorf("output still contains token: %q", out)
	}
	if strings.Contains(out, pin) {
		t.Errorf("output still contains pin: %q", out)
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Errorf("output missing [REDACTED] marker: %q", out)
	}
	if !strings.Contains(out, "[REDACTED_TOKEN]") {
		t.Errorf("output missing [REDACTED_TOKEN] marker: %q", out)
	}
	if !strings.Contains(out, "[REDACTED_PIN]") {
		t.Errorf("output missing [REDACTED_PIN] marker: %q", out)
	}
}

func TestRedactingHandlerRedactsAttrs(t *testing.T) {
	launchSecret, err := NewLaunchSecret()
	if err != nil {
		t.Fatalf("NewLaunchSecret: %v", err)
	}
	r := NewRedactor()
	r.AddSecret(launchSecret)

	var buf bytes.Buffer
	handler := NewRedactingHandler(slog.NewJSONHandler(&buf, nil), r)
	logger := slog.New(handler)

	logger.Info("authenticating with secret="+launchSecret+" pin 849201",
		slog.String("Authorization", "Bearer cd_tok_x"),
		slog.String("x-cyberdeck-launch-secret", launchSecret),
		slog.String("note", "pin 849201 ok"),
	)

	out := buf.String()
	for _, leaked := range []string{launchSecret, "cd_tok_x", "849201"} {
		if strings.Contains(out, leaked) {
			t.Errorf("log output leaks %q: %s", leaked, out)
		}
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Errorf("log output missing [REDACTED]: %s", out)
	}
}

func TestRedactorConcurrent(t *testing.T) {
	r := NewRedactor()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			r.AddSecret("secret-value")
		}()
		go func() {
			defer wg.Done()
			_ = r.Redact("secret-value cd_tok_abc 849201")
		}()
	}
	wg.Wait()
}
