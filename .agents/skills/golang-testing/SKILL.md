---
name: golang-testing
description: Table-driven Go unit tests, race detector validation, and deterministic integration testing. Use when adding or auditing tests across Go packages.
---
# Go Testing Standards
1. Write table-driven tests with t.Parallel() where isolated, t.TempDir() for filesystem persistence, and ephemeral ports (127.0.0.1:0) for HTTP/WS tests.
2. Always run go test -race -count=1 ./... after modifying Go code.
3. Test failure paths explicitly: missing launch secrets (401), unpaired public requests (401), insufficient capability scopes (403), crash-safe atomic writes, and unsubscribe leak cleanup.
4. Avoid arbitrary time.Sleep synchronization in tests; use channels, contexts, or polling deadlines.
