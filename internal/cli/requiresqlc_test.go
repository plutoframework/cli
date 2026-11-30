package cli

import (
	"os/exec"
	"strings"
	"testing"
)

// requireSQLC fails when sqlc is absent or cannot run outside the repository,
// because ARCH612 fails closed and the candidate profile treats every missing
// prerequisite as fatal.
func requireSQLC(t *testing.T) {
	t.Helper()

	path, err := exec.LookPath("sqlc")
	if err != nil {
		t.Fatal("sqlc is required:", err)
	}

	// Version-manager shims resolve per directory, so probe from a temp
	// directory outside the repository, as the checks themselves run there.
	probe := exec.Command(path, "version")
	probe.Dir = t.TempDir()

	if out, err := probe.CombinedOutput(); err != nil {
		t.Fatalf(
			"sqlc at %s is not runnable outside the repository "+
				"(unresolved version-manager shim?): %v: %s",
			path, err, strings.TrimSpace(string(out)),
		)
	}
}
