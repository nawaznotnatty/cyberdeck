#!/usr/bin/env bash
set -euo pipefail
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -tags osusergo,netgo -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -tags osusergo,netgo -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -o /dev/null ./cmd/cyberdeck
CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -o /dev/null ./cmd/cyberdeck
! grep -rnE "gorilla/websocket|WinRing0|import \"C\"" cmd/ internal/
echo "ALL VERIFY GATES PASSED"
