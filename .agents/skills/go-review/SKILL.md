---
name: go-review
description: Final Go code review pass auditing concurrency leaks, error handling, race safety, and invariant compliance. Invoke via /go-review after build completion.
---
# Go Code Review Pass
Audit git diff and Go packages for goroutine leaks, unchecked errors, mutex lock ordering, missing context cancellation, CGO leaks, and any occurrence of banned dependencies (gorilla/websocket, WinRing0, UPX). Report concrete file:line findings and apply verified fixes.
