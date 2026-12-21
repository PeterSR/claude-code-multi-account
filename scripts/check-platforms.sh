#!/usr/bin/env bash
# Checks that everything, tests included, compiles for each system and architecture.
set -u
cd "$(dirname "$0")/.."
failed=0
for t in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  if CGO_ENABLED=0 GOOS=${t%/*} GOARCH=${t#*/} go vet ./... && CGO_ENABLED=0 GOOS=${t%/*} GOARCH=${t#*/} go build -o /dev/null ./cmd/ccma; then
    echo "$t ok"
  else
    echo "$t FAILED"; failed=1
  fi
done
exit $failed
