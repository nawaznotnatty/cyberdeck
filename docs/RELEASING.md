# Releasing Cyberdeck

## 1. GoReleaser & Zero-Compression Policy

- Every desktop release artifact (`linux/amd64`, `linux/arm64`, `windows/amd64`, `windows/arm64`, `darwin/amd64`, `darwin/arm64`) and edge satellite artifact (`linux/arm` GOARM=7, `linux/arm64`) compiles with `CGO_ENABLED=0` (`-tags osusergo,netgo` on Linux).
- Windows executables embed PE `VSVersionInfo` metadata (`CompanyName`, `ProductName`, `FileVersion`, `FileDescription`, `LegalCopyright`) via `go-winres` from `cmd/cyberdeck/winres/winres.json`.
- **Zero executable packing on Windows:** binaries are shipped uncompressed to preserve code-signing integrity and avoid antivirus heuristic false positives.
- GoReleaser generates SHA-256 `checksums.txt` signed with Sigstore `cosign` (keyless OIDC in GitHub Actions).

## 2. Microsoft WDSI False-Positive Submission

If a newly tagged unsigned Windows binary triggers a SmartScreen or Defender heuristic alert:
1. Submit the uncompressed `cyberdeck.exe` from the GitHub Release to Microsoft Security Intelligence (WDSI): https://www.microsoft.com/en-us/wdsi/filesubmission
2. Select **Software developer**, attach the release SHA-256 from `checksums.txt`, and link the exact GitHub Release URL and MIT source repository.

## 3. Code Signing (SignPath Foundation)

Free open-source code signing is supported via SignPath Foundation once the repository meets its eligibility criteria:
- Source builds are completely reproducible via `.github/workflows/release.yml`.
- All release commits are reviewed and tagged from `main`.
- Configure SignPath policy to sign `cyberdeck.exe` artifacts before publishing `checksums.txt`.

## 4. Android Kiosk APK & F-Droid

- Built reproducibly in Docker via `clients/android/Dockerfile` + `clients/android/build.sh` with zero AndroidX and zero proprietary blobs.
- Store metadata lives in `clients/android/fastlane/metadata/android/en-US/` with changelogs kept strictly under F-Droid's 500-character limit.
