package releasecheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("could not locate repository root containing go.mod")
	return ""
}

func TestContractCIWorkflowInvariants(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("read .github/workflows/ci.yml: %v", err)
	}
	ci := string(raw)

	// Invariant 1 (CGO_ENABLED=0 + 4+ targets), Invariant 5 (es5-gate), Invariant 6 & 7 (forbidden checks)
	for _, want := range []string{
		"es5-gate",
		"TestContractLegacyES5Gate",
		"CGO_ENABLED=0",
		"go test -race",
		"linux",
		"windows",
		"darwin",
		"amd64",
		"arm64",
		"./cmd/cyberdeck",
		"./cmd/cyberdeck-satellite",
	} {
		if !strings.Contains(ci, want) {
			t.Fatalf(".github/workflows/ci.yml missing required invariant token %q", want)
		}
	}
}

func TestContractReleaseWorkflowInvariants(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatalf("read .github/workflows/release.yml: %v", err)
	}
	rel := string(raw)

	for _, want := range []string{
		"CGO_ENABLED=0",
		"SHA256SUMS",
		"es5-gate",
		"linux",
		"windows",
		"darwin",
		"amd64",
		"arm64",
		"./cmd/cyberdeck",
		"./cmd/cyberdeck-satellite",
	} {
		if !strings.Contains(rel, want) {
			t.Fatalf(".github/workflows/release.yml missing required release token %q", want)
		}
	}

	// Invariant 9: Windows artifacts must NEVER be UPX-packed.
	for _, line := range strings.Split(rel, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		lower := strings.ToLower(trimmed)
		if strings.Contains(lower, "upx ") || strings.HasPrefix(lower, "upx") {
			t.Fatalf("Invariant 9 violation: release.yml invokes UPX on line %q", trimmed)
		}
	}
}

func TestContractREADMEOperatorDocs(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	doc := string(raw)
	for _, want := range []string{
		"Cyberdeck",
		"CGO_ENABLED=0",
		"--doctor",
		"--safe",
		"/app/",
		"/legacy/",
		"/api/render/frame.png",
		"cyberdeck-satellite",
		"X-Cyberdeck-Launch-Secret",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("README.md missing operator documentation section/token %q", want)
		}
	}
}
