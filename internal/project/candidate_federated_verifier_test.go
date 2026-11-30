package project

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The generated external token verifier, key set cache and trust rules have
// no database dependency, so they run here for real: the managed files of a
// federated manifest are rendered into a scratch module together with a unit
// test and executed with the race detector.
func TestFederatedVerifierRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles a scratch module")
	}

	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}

	m := federatedFixture(t)

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()

	for _, path := range []string{
		"internal/ports/machineauth/machineauth_gen.go",
		machineStorageFile,
		machineFederatedFile,
		machineJWTFile,
	} {
		if len(files[path]) == 0 {
			t.Fatalf("missing %s", path)
		}

		target := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(target, files[path], 0o644); err != nil {
			t.Fatal(err)
		}
	}

	test, err := os.ReadFile("testdata/federated_verifier_test.go.txt")
	if err != nil {
		t.Fatal(err)
	}

	directory := filepath.Join(root, "internal", "storage", "machineauth")
	if err := os.WriteFile(
		filepath.Join(directory, "verifier_test.go"), test, 0o644,
	); err != nil {
		t.Fatal(err)
	}

	module := "module " + m.Project.Module + "\n\ngo 1.25\n\n" +
		"require github.com/jackc/pgx/v5 v5.9.2\n"
	if err := os.WriteFile(
		filepath.Join(root, "go.mod"), []byte(module), 0o644,
	); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) string {
		command := exec.Command("go", args...)
		command.Dir = root

		command.Env = append(
			os.Environ(),
			"GOFLAGS=-mod=mod",
			"GOSUMDB=off",
			"GOWORK=off",
		)

		output, err := command.CombinedOutput()
		if err != nil {
			text := string(output)

			// Resolving the driver needs the module cache or a network.
			for _, offline := range []string{
				"dial tcp", "lookup ", "module lookup disabled",
				"go: downloading", "permission denied",
			} {
				if strings.Contains(text, offline) {
					t.Skip("the scratch module cannot resolve pgx: " + text)
				}
			}

			t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, text)
		}

		return string(output)
	}

	run("vet", "./...")
	run("test", "-race", "-count=1", "./...")
}
