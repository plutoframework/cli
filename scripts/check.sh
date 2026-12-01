#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
go run ./scripts/commentspacing -formatter "$PWD/scripts/golangci.sh" .
go run ./scripts/readability .
./scripts/lint.sh ./...
go vet ./...

# internal/cli compiles many generated apps: ~510s idle, longer under load.
# Go's default 10m timeout panics there, so allow 20m (override with
# PLUTO_TEST_TIMEOUT).
go test -timeout "${PLUTO_TEST_TIMEOUT:-20m}" ./...
go build ./cmd/pluto
