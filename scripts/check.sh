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
# 10m test timeout is too tight under load. With the candidate profile
# environment (sibling sources and a database) the same suite also runs the
# candidate end-to-end tests and takes about 2250s. The explicit 44m timeout
# leaves headroom for that run; raise it if the suite grows, or override it
# per run with PLUTO_TEST_TIMEOUT.
timeout="${PLUTO_TEST_TIMEOUT:-44m}"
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
sqlc_bin=""
trap 'rm -f "$lane"; [ -z "$sqlc_bin" ] || rm -rf "$sqlc_bin"' EXIT

# The lane needs a runnable sqlc. Hosts without mise (such as CI) have none,
# so install the version pinned in mise.toml into a temporary directory.
if [ -z "$runner" ] && ! command -v sqlc >/dev/null 2>&1; then
  sqlc_version="$(sed -n \
    's|^"go:github.com/sqlc-dev/sqlc/cmd/sqlc" = "\(.*\)"$|\1|p' mise.toml)"
  if [ -z "$sqlc_version" ]; then
    echo "sqlc version not found in mise.toml" >&2
    exit 1
  fi
  sqlc_bin="$(mktemp -d)"
  # sqlc needs a newer Go than CI installs, and CI sets GOTOOLCHAIN=local.
  # Allow the toolchain download for this one command only.
  GOTOOLCHAIN=auto GOBIN="$sqlc_bin" go install \
    "github.com/sqlc-dev/sqlc/cmd/sqlc@v$sqlc_version"
  PATH="$sqlc_bin:$PATH"
  export PATH
fi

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

# Candidate delivery sealing lane: the generated-application tests behind the
# at-rest sealing and decrypted-sender criteria skip when candidate modules
# are missing from the module cache. In the candidate profile they fail
# instead, and this lane runs them verbosely and requires each to pass.
if [ "${PLUTO_CLI_CANDIDATE_PROFILE:-}" = "1" ]; then
  seal="$(mktemp)"
  trap 'rm -f "$lane" "$seal"; [ -z "$sqlc_bin" ] || rm -rf "$sqlc_bin"' EXIT
  # shellcheck disable=SC2086
  if ! $runner go test -timeout "$timeout" -count=1 -v -run \
    '^(TestDeliverySecretsAreSealedAtRest|TestDeliveryWorkerPassesTheDecryptedMessage)$' \
    ./internal/project >"$seal" 2>&1; then
    cat "$seal"
    echo "candidate delivery sealing lane failed" >&2
    exit 1
  fi
  for name in TestDeliverySecretsAreSealedAtRest \
    TestDeliveryWorkerPassesTheDecryptedMessage; do
    if ! grep -q "^--- PASS: $name " "$seal"; then
      cat "$seal"
      echo "candidate delivery sealing lane: $name did not pass" >&2
      exit 1
    fi
    grep "^--- PASS: $name " "$seal"
  done
fi
go build ./cmd/pluto
