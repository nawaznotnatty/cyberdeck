---
name: cyberdeck-zero-cgo
description: Enforces Pure-Go CGO_ENABLED=0 cross-compilation and banned dependency rules across cmd/ and internal/. Use whenever adding Go dependencies, OS providers, or release configs.
---
# Cyberdeck Zero-CGO & Dependency Gate
1. Before importing any third-party Go module, run go get and go doc to verify exact exported symbols and CGO_ENABLED=0 compatibility.
2. Never import github.com/gorilla/websocket; use github.com/coder/websocket with idle read deadline = ping_interval + pong_timeout.
3. Never bundle or reference WinRing0.sys / WinRing0x64.sys and never use UPX on Windows binaries.
4. Every OS provider change must pass CGO_ENABLED=0 builds for linux/amd64, linux/arm64, windows/amd64, windows/arm64, darwin/amd64, and darwin/arm64 (with -tags osusergo,netgo on Linux).
