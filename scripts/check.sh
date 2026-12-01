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
  runner="mise exec --"
else
  runner=""
fi
# shellcheck disable=SC2086
$runner go test -timeout "$timeout" ./...

# Candidate lane: generates the SCIM application (integration token principal
# and custom wire profile) against pinned library revisions from the module
# proxy, compiles it, runs pluto vet and runs its race tests. Unlike the
# tests above it must not skip: a skipped or missing run fails the check.
lane="$(mktemp)"
trap 'rm -f "$lane"' EXIT
# shellcheck disable=SC2086
if ! PLUTO_CLI_SCIM_PINNED=1 $runner go test -timeout "$timeout" -count=1 \
  -v -run '^TestCandidateSCIMPinned$' ./internal/cli >"$lane" 2>&1; then
  cat "$lane"
  echo "candidate SCIM lane failed" >&2
  exit 1
fi
if ! grep -q '^--- PASS: TestCandidateSCIMPinned ' "$lane"; then
  cat "$lane"
  echo "candidate SCIM lane did not run (skipped or missing)" >&2
  exit 1
fi
grep '^--- PASS: TestCandidateSCIMPinned ' "$lane"
go build ./cmd/pluto
