# Releasing Cyberdeck

## 1. GoReleaser, Zero-Compression & Signing Policy

- Every desktop artifact (`linux/amd64`, `linux/arm64`, `windows/amd64`, `windows/arm64`, `darwin/amd64`, `darwin/arm64`) and edge satellite artifact (`linux/arm` GOARM=7, `linux/arm64`) compiles with **Pure-Go `CGO_ENABLED=0`** using the patched toolchain declared in `go.mod` (`go 1.27.5`, `-tags osusergo,netgo` on Linux).
- `.goreleaser.yml` emits **separate archives per binary family** so every archive carries exactly one binary plus `LICENSE` and `README.md`:
  - `cyberdeck_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows)
  - `cyberdeck-satellite_<version>_linux_<arch>.tar.gz` (`armv7`, `arm64`)
- Windows executables embed PE `VSVersionInfo` metadata (`CompanyName`, `ProductName`, `FileVersion`, `FileDescription`, `LegalCopyright`) via `go-winres` from `cmd/cyberdeck/winres/winres.json`.
- **Zero executable packing on Windows:** binaries ship uncompressed to preserve code-signing integrity and avoid antivirus heuristic false positives.
- GoReleaser generates SHA-256 `checksums.txt` signed with **Sigstore Cosign `v3.1.5`** (keyless OIDC via `sigstore/cosign-installer@v4.1.4`) producing the unified bundle `checksums.txt.sigstore.json`.

### Verifying Release Checksums

```bash
cosign verify-blob \
  --certificate-identity-regexp "https://github.com/nawaznotnatty/cyberdeck/.github/workflows/release.yml@refs/tags/v*" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  --bundle checksums.txt.sigstore.json \
  checksums.txt

sha256sum -c checksums.txt --ignore-missing
```

## 2. CI / Release Pipeline (`v*` Tags)

GitHub Actions workflows (`.github/workflows/{ci.yml,release.yml,release-rollback.yml}`) target Node 24 action majors (`actions/checkout@v7`, `actions/setup-go@v7`, `actions/setup-node@v7`, `actions/upload-artifact@v7`, `goreleaser/goreleaser-action@v7`, `sigstore/cosign-installer@v4.1.4`).

Before tagging a release:
1. Bump version metadata consistently: `cmd/cyberdeck/main.go`, `cmd/cyberdeck-satellite/main.go`, `cmd/cyberdeck/winres/winres.json`, `web/package.json`, `web/package-lock.json`, `clients/android/AndroidManifest.xml` (`versionCode` + `versionName`), and add `clients/android/fastlane/metadata/android/en-US/changelogs/<versionCode>.txt` (`<= 500` chars). (MCP `serverInfo.version` derives automatically from `main.version`, which GoReleaser overrides from the tag via `-ldflags "-X main.version={{ .Version }}"`.)
2. Move curated user-facing notes from `## [Unreleased]` to `## [X.Y.Z] - YYYY-MM-DD` in `CHANGELOG.md` and update the compare links at the bottom of the file.
3. Run locally:
   ```bash
   ./scripts/check-version.sh && ./scripts/verify.sh && ./scripts/verify_features.sh
   ```
4. Commit and push an annotated tag (`git tag -a vX.Y.Z -m "..." && git push origin main vX.Y.Z`). Note: `scripts/check-version.sh --tag "$TAG"` runs inside `.github/workflows/release.yml` and rejects tags that disagree with version metadata or lack a `CHANGELOG.md` entry.
5. `.github/workflows/release.yml` automatically runs `npm ci`, `npm audit --audit-level=high`, `./scripts/verify.sh`, `./scripts/verify_features.sh`, builds `cyberdeck-kiosk.apk` + SHA-256 (cleaning `/src/build` and fixing ownership inside Docker so GoReleaser archive globs stay clean), executes GoReleaser (with pinned `go-winres@v0.3.3`), signs `checksums.txt`, and uploads all 12 assets to the GitHub Release.

### Local Git Hooks (Recommended)

Enable the version-controlled pre-commit hook (secret checks, `gofmt`, banned-invariant audit, and version parity when version files are staged):

```bash
git config core.hooksPath .githooks
```

### Rollback Procedure

If a published release exhibits a regression, trigger **Actions → Release Rollback** (`.github/workflows/release-rollback.yml`) with `bad_tag` and `fallback_tag`. It marks the faulty release as prerelease (`--latest=false`) and promotes the healthy fallback release back to `latest`.

## 3. Microsoft WDSI False-Positive Submission

If a newly tagged unsigned Windows binary triggers a SmartScreen or Defender heuristic alert:
1. Submit the uncompressed `cyberdeck.exe` from the GitHub Release to Microsoft Security Intelligence (WDSI): https://www.microsoft.com/en-us/wdsi/filesubmission
2. Select **Software developer**, attach the release SHA-256 from `checksums.txt`, and link the exact GitHub Release URL and MIT source repository.

## 4. Code Signing (SignPath Foundation)

Free open-source code signing is supported via SignPath Foundation once eligibility criteria are met:
- Source builds are reproducible via `.github/workflows/release.yml`.
- All release commits are reviewed and tagged from `main`.
- Configure SignPath policy to sign `cyberdeck.exe` artifacts before publishing `checksums.txt`.

## 5. Android Kiosk APK & F-Droid

- **Docker (zero local SDK):** `docker build -t cyberdeck-android-builder clients/android && docker run --rm -v "$PWD/clients/android:/src" cyberdeck-android-builder`
- **Local SDK:** requires JDK 17+, `platforms;android-35`, and `build-tools;35.0.0` under `$ANDROID_HOME` (default `/opt/android-sdk`), then run `./clients/android/build.sh`.
- **Release signing:** export `KEYSTORE_PATH`, `KEYSTORE_PASS`, `KEY_ALIAS` (and optional `KEY_PASS`); local builds without those variables fall back to a debug keystore.
- **Zero AndroidX & zero proprietary blobs:** metadata lives in `clients/android/fastlane/metadata/android/en-US/` with changelogs capped at 500 characters for F-Droid compatibility.
