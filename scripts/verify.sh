#!/usr/bin/env bash
set -euo pipefail
go vet ./...
# Hard ES5 CI Gate (ADR 0005 / Invariant 5)
go test -count=1 -v -run TestContractLegacyES5Gate ./internal/ui/legacy/...
go test -race -count=1 ./...
for target in \
  "linux amd64 -tags osusergo,netgo" \
  "linux arm64 -tags osusergo,netgo" \
  "windows amd64" \
  "windows arm64" \
  "darwin amd64" \
  "darwin arm64"; do
  read -r goos goarch extra <<< "$target"
  # shellcheck disable=SC2086
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build $extra -o /dev/null ./cmd/cyberdeck
  # shellcheck disable=SC2086
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build $extra -o /dev/null ./cmd/cyberdeck-satellite
done
! grep -rnE "gorilla/websocket|WinRing0|import \"C\"" cmd/ internal/
echo "ALL VERIFY GATES PASSED"
