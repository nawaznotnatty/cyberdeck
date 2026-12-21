package releasecheck

import (
	"os"
	"path/filepath"
	"regexp"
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

var bannedPackRE = regexp.MustCompile(`(?i)\bup` + `x\b`)

func assertNoBannedPacker(t *testing.T, path, content string) {
	t.Helper()
	for i, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if bannedPackRE.MatchString(trimmed) {
			t.Fatalf("%s:%d invokes banned UPX packer: %q", path, i+1, trimmed)
		}
	}
}

func TestContractCIWorkflowInvariants(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatalf("read .github/workflows/ci.yml: %v", err)
	}
	ci := string(raw)

	for _, want := range []string{
		"npm --prefix web run verify",
		"./scripts/verify.sh",
		"./scripts/verify_features.sh",
		"go test -race",
		"govulncheck",
		"goreleaser",
		"clients/android",
	} {
		if !strings.Contains(ci, want) {
			t.Fatalf(".github/workflows/ci.yml missing required invariant token %q", want)
		}
	}
	assertNoBannedPacker(t, ".github/workflows/ci.yml", ci)
}

func TestContractReleaseAndGoReleaserInvariants(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)

	relRaw, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatalf("read .github/workflows/release.yml: %v", err)
	}
	rel := string(relRaw)
	for _, want := range []string{
		"./scripts/check-version.sh",
		"./scripts/verify.sh",
		"./scripts/verify_features.sh",
		"sigstore/cosign-installer",
		"goreleaser/goreleaser-action",
		"clients/android",
		"sha256sum",
	} {
		if !strings.Contains(rel, want) {
			t.Fatalf(".github/workflows/release.yml missing required token %q", want)
		}
	}
	assertNoBannedPacker(t, ".github/workflows/release.yml", rel)

	grRaw, err := os.ReadFile(filepath.Join(root, ".goreleaser.yml"))
	if err != nil {
		t.Fatalf("read .goreleaser.yml: %v", err)
	}
	gr := string(grRaw)
	for _, want := range []string{
		"CGO_ENABLED=0",
		"osusergo",
		"netgo",
		"./cmd/cyberdeck",
		"./cmd/cyberdeck-satellite",
		"goos: [linux]",
		"goos: [windows]",
		"goos: [darwin]",
		"goarch: [amd64, arm64]",
		"goarch: [arm, arm64]",
		`goarm: ["7"]`,
		"go-winres",
		"checksums.txt",
		"algorithm: sha256",
		"cmd: cosign",
	} {
		if !strings.Contains(gr, want) {
			t.Fatalf(".goreleaser.yml missing required token %q", want)
		}
	}
	assertNoBannedPacker(t, ".goreleaser.yml", gr)
}

func TestContractWebToolchainAndDesignSystemDocs(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)

	pkgRaw, err := os.ReadFile(filepath.Join(root, "web", "package.json"))
	if err != nil {
		t.Fatalf("read web/package.json: %v", err)
	}
	pkg := string(pkgRaw)
	for _, want := range []string{
		"es-check",
		"@babel/core",
		"@babel/preset-env",
		"esbuild",
		"typescript",
		"check:es5",
		"check:css",
		"verify",
	} {
		if !strings.Contains(pkg, want) {
			t.Fatalf("web/package.json missing required token %q", want)
		}
	}

	claudeRaw, err := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	if err != nil {
		t.Fatalf("read CLAUDE.md: %v", err)
	}
	claude := string(claudeRaw)
	for _, section := range []string{
		"## 1. Token Definitions",
		"## 2. Component Library",
		"## 3. Frameworks & Libraries",
		"## 4. Asset Management",
		"## 5. Icon System",
		"## 6. Styling Approach",
		"## 7. Project Structure",
	} {
		if !strings.Contains(claude, section) {
			t.Fatalf("CLAUDE.md missing required Design System section %q", section)
		}
	}
}

func TestContractREADMEOperatorDocs(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	doc := string(raw)
	for _, want := range []string{
		"Cyberdeck",
		"CGO_ENABLED=0",
		"X-Cyberdeck-Launch-Secret",
		"/app/",
		"/legacy/",
		"/api/v1/render/frame.png",
		"cyberdeck-satellite",
		"--config",
		"--bind-admin",
		"--bind-public",
		"--headless",
		"--safe",
		"--allow-legacy-http",
		"--allow-root",
		"--sensor-bridge-url",
		"--doctor",
		"--list-plugins",
		"--emit-mcp-config",
		"--version",
		"--host",
		"--pair-token",
		"--host-fp",
		"--satellite-hardware",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("README.md missing operator flag/doc token %q", want)
		}
	}
}
