#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
go run ./scripts/commentspacing -formatter "$PWD/scripts/golangci.sh" .
go run ./scripts/readability .
./scripts/lint.sh ./...
go vet ./...

# Tests run sqlc from temp directories outside this repository. A mise shim
# picks its version from cwd and fails there, so mise exec puts the pinned
# tool bin directories on PATH instead.
if command -v mise >/dev/null 2>&1; then
  mise exec -- go test ./...
else
  go test ./...
fi
go build ./cmd/pluto
