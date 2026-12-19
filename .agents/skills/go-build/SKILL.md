---
name: go-build
description: Targeted Go build and cross-compilation diagnostic and fix loop across Linux, Windows, and macOS (CGO_ENABLED=0). Invoke via /go-build when compilation fails.
---
# Go Build Fix Loop
Run CGO_ENABLED=0 builds across linux/amd64, linux/arm64, windows/amd64, windows/arm64, darwin/amd64, and darwin/arm64. Inspect build tag mismatches, missing syscall stubs, or accidental CGO imports, fix cleanly, and re-verify until all 6 targets exit 0.
