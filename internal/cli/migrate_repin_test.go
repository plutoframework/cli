package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/plutoframework/cli/internal/migrate"
	"github.com/plutoframework/cli/internal/project"
)

const (
	repinOldCore   = "v0.4.1-0.20261102070227-3449390f91e7"
	repinOldStore  = "v0.1.1-0.20261102070227-3449390f91e7"
	repinNewCore   = "v0.4.1-0.20261103080000-aaaaaaaaaaaa"
	repinNewStore  = "v0.1.1-0.20261103080000-aaaaaaaaaaaa"
	repinOldCoreSm = "github.com/plutoframework/pluto-core " +
		repinOldCore + " h1:old=\n"
	repinNewCoreSm = "github.com/plutoframework/pluto-core " +
		repinNewCore + " h1:new=\n"
)

func repinPins() map[string]string {
	auth := "v0.4.1-0.20261102065147-632011b2bd3c"
	rbac := "v0.1.1-0.20261102064956-ad4dc810cc64"
	jobs := "v0.1.2-0.20261102064703-75661f11d328"
	prefix := "github.com/plutoframework/pluto-"

	return map[string]string{
		prefix + "auth":                  auth,
		prefix + "auth/methods/password": auth,
		prefix + "auth/stores/postgres":  "v0.5.1-0.20261102065147-632011b2bd3c",
		prefix + "rbac":                  rbac,
		prefix + "rbac/identity":         "v0.0.0-20261102064956-ad4dc810cc64",
		prefix + "core":                  repinOldCore,
		prefix + "core/stores/postgres":  repinOldStore,
		prefix + "jobs":                  jobs,
		prefix + "jobs/stores/postgres":  "v0.1.1-0.20261102064703-75661f11d328",
	}
}

// repinApplication scaffolds a published app and adopts pins offline through
// the migration engine, then commits it.
func repinApplication(t *testing.T) string {
	t.Helper()

	root := temporary(t)
	mustInvoke(
		t,
		root,
		"--no-input", "init", ".",
		"--name", "repin",
		"--module", "example.test/repin",
		"--env-prefix", "REPIN_",
		"--multi-tenant",
		"--no-mise", "--no-fnox", "--no-docker",
	)

	plan, err := migrate.Build(root, migrate.ProfileCandidate, migrate.Options{
		Sources: project.BoundaryProfile{Pins: repinPins()},
		Sums:    []byte(repinOldCoreSm),
	})
	if err != nil || plan.Blocked {
		t.Fatalf("adopt pins: %v %+v", err, plan.Manual)
	}

	if err := migrate.Write(plan); err != nil {
		t.Fatal(err)
	}

	commitAll(t, root)

	return root
}

// invokeWith runs pluto with a fake offline pin resolver.
func invokeWith(
	t *testing.T,
	root string,
	pinner pinFunc,
	args ...string,
) (string, error) {
	t.Helper()

	var output bytes.Buffer

	command := New(Options{
		Directory: root,
		Out:       &output,
		Err:       &output,
		In:        strings.NewReader(""),
		Version:   "test",
		pinner:    pinner,
	})
	command.SetArgs(args)

	err := command.ExecuteContext(context.Background())

	return output.String(), err
}

// fakePinner resolves the core revision to the new pins and keeps the rest.
func fakePinner(
	_ context.Context,
	profile project.BoundaryProfile,
) (project.BoundaryProfile, []byte, error) {
	pins := map[string]string{}
	for module, version := range profile.Pins {
		pins[module] = version
	}

	if profile.CoreRevision != "" {
		prefix := "github.com/plutoframework/pluto-core"
		pins[prefix] = repinNewCore
		pins[prefix+"/stores/postgres"] = repinNewStore
	}

	profile.Pins = pins
	profile.CoreRevision = ""

	return profile, []byte(repinNewCoreSm), nil
}

func TestMigrateRepinDryRunPrintsChangesAndWritesNothing(t *testing.T) {
	root := repinApplication(t)
	before := snapshot(t, root)

	output, err := invokeWith(
		t, root, fakePinner,
		"--no-input", "migrate", "--repin", "--dry-run",
		"--candidate-core-revision", strings.Repeat("a", 40),
	)
	if err != nil {
		t.Fatalf("dry run: %v\n%s", err, output)
	}

	for _, want := range []string{
		"Dry run: nothing written.",
		"M pluto.toml",
		"M go.mod",
		"M go.sum",
		"pluto-core " + repinOldCore + " -> " + repinNewCore,
		"+github.com/plutoframework/pluto-core " + repinNewCore,
		"-github.com/plutoframework/pluto-core " + repinOldCore,
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("dry run lacks %q:\n%s", want, output)
		}
	}

	if !strings.Contains(output, "Changes (3):") ||
		strings.Contains(output, "managed.lock") {
		t.Fatalf("dry run changes more than pins, go.mod, go.sum:\n%s", output)
	}

	after := snapshot(t, root)
	if len(after) != len(before) {
		t.Fatalf("dry run changed the file set")
	}

	for name, sum := range before {
		if after[name] != sum {
			t.Fatalf("dry run modified %s", name)
		}
	}
}

func TestMigrateRepinBadCommitWritesNothing(t *testing.T) {
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "-mod=mod")

	root := repinApplication(t)
	before := snapshot(t, root)

	for name, revision := range map[string]string{
		"short hash":   "abc1234",
		"branch":       "main",
		"uppercase":    strings.Repeat("A", 40),
		"unknown hash": strings.Repeat("0", 40),
	} {
		t.Run(name, func(t *testing.T) {
			output, err := invoke(
				t, root,
				"--no-input", "migrate", "--repin",
				"--candidate-core-revision", revision,
			)
			if err == nil {
				t.Fatalf("bad revision accepted:\n%s", output)
			}

			after := snapshot(t, root)
			if len(after) != len(before) {
				t.Fatalf("bad revision changed the file set")
			}

			for file, sum := range before {
				if after[file] != sum {
					t.Fatalf("bad revision modified %s", file)
				}
			}
		})
	}
}

func TestMigrateRepinRejectsUnsupportedApplications(t *testing.T) {
	commit := strings.Repeat("a", 40)

	published := temporary(t)
	mustInvoke(
		t,
		published,
		"--no-input", "init", ".", "--name", "plain", "--multi-tenant",
		"--no-mise", "--no-fnox", "--no-docker",
	)
	commitAll(t, published)

	output, err := invokeWith(
		t, published, fakePinner,
		"--no-input", "migrate", "--repin", "--candidate-core-revision",
		commit,
	)
	if err == nil || !strings.Contains(err.Error(), "candidate profile") {
		t.Fatalf("published app re-pinned: %v\n%s", err, output)
	}

	local := temporary(t)
	mustInvoke(
		t,
		local,
		"--no-input", "init", ".", "--name", "local", "--multi-tenant",
		"--no-mise", "--no-fnox", "--no-docker",
	)

	paths := fakeCandidateSources(t)

	plan, err := migrate.Build(local, migrate.ProfileCandidate, migrate.Options{
		Sources: project.BoundaryProfile{
			AuthSource: paths[1],
			RBACSource: paths[3],
			CoreSource: paths[5],
			JobsSource: paths[7],
		},
	})
	if err != nil || plan.Blocked {
		t.Fatalf("adopt sources: %v %+v", err, plan.Manual)
	}

	if err := migrate.Write(plan); err != nil {
		t.Fatal(err)
	}

	commitAll(t, local)

	output, err = invokeWith(
		t, local, fakePinner,
		"--no-input", "migrate", "--repin", "--candidate-core-revision",
		commit,
	)
	if err == nil || !strings.Contains(err.Error(), "local source") {
		t.Fatalf("local-source library re-pinned: %v\n%s", err, output)
	}

	root := repinApplication(t)

	_, err = invokeWith(
		t, root, fakePinner,
		"--no-input", "migrate", "--repin",
	)
	if err == nil || !strings.Contains(err.Error(), "revision") {
		t.Fatalf("repin without a revision accepted: %v", err)
	}

	if err := os.WriteFile(
		filepath.Join(root, "dirty.txt"),
		[]byte("x"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	_, err = invokeWith(
		t, root, fakePinner,
		"--no-input", "migrate", "--repin", "--candidate-core-revision",
		commit,
	)
	if err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("dirty tree accepted: %v", err)
	}
}

func TestMigrateRepinMissingModuleWritesNothing(t *testing.T) {
	root := repinApplication(t)
	before := snapshot(t, root)

	missing := func(
		_ context.Context,
		profile project.BoundaryProfile,
	) (project.BoundaryProfile, []byte, error) {
		return profile, nil, errors.New(
			"pluto-core/stores/postgres is not provided by commit " +
				profile.CoreRevision,
		)
	}

	output, err := invokeWith(
		t, root, missing,
		"--no-input", "migrate", "--repin",
		"--candidate-core-revision", strings.Repeat("b", 40),
	)
	if err == nil || !strings.Contains(err.Error(), "not provided") {
		t.Fatalf("commit missing a module accepted: %v\n%s", err, output)
	}

	after := snapshot(t, root)
	if len(after) != len(before) {
		t.Fatal("failed re-pin changed the file set")
	}

	for name, sum := range before {
		if after[name] != sum {
			t.Fatalf("failed re-pin modified %s", name)
		}
	}
}
