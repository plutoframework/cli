#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
go run ./scripts/commentspacing -formatter "$PWD/scripts/golangci.sh" .
go run ./scripts/readability .
./scripts/lint.sh ./...
go vet ./...

# Tests run sqlc from temp directories outside this repository. A mise shim
# picks its version from cwd and fails there, so mise exec puts the pinned
# tool bin directories on PATH instead. The internal/cli suite compiles
# generated applications and takes about 510s on an idle host, so Go's default
# 10m test timeout is too tight under load. The explicit 20m timeout leaves
# roughly double the idle runtime as headroom; raise it if the suite grows, or
# override it per run with PLUTO_TEST_TIMEOUT.
timeout="${PLUTO_TEST_TIMEOUT:-20m}"
if command -v mise >/dev/null 2>&1; then
  mise exec -- go test -timeout "$timeout" ./...
else
  go test -timeout "$timeout" ./...
fi
go build ./cmd/pluto
