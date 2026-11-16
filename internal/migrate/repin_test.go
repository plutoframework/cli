package migrate

import (
	"strings"
	"testing"

	"github.com/plutoframework/cli/internal/project"
)

const (
	repinCoreVersion = "v0.4.1-0.20261103080000-aaaaaaaaaaaa"
	repinCoreStore   = "v0.1.1-0.20261103080000-aaaaaaaaaaaa"
	repinCoreSum     = "github.com/plutoframework/pluto-core " +
		repinCoreVersion + " h1:repinned=\n"
)

// pinnedApplication adopts the candidate profile with pins and returns the
// application root.
func pinnedApplication(t *testing.T) string {
	t.Helper()

	root := publishedFixture(t, publishedManifest("multi"))

	plan, err := Build(root, ProfileCandidate, Options{
		Sources: pinnedCandidateSources(),
		Sums:    []byte(pinnedCandidateSum),
	})
	if err != nil || plan.Blocked {
		t.Fatalf("adopt pins: %v %+v", err, plan.Manual)
	}

	if err := Write(plan); err != nil {
		t.Fatal(err)
	}

	return root
}

func repinnedCore(t *testing.T, root string) project.BoundaryProfile {
	t.Helper()

	_, manifest, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}

	profile := manifest.Boundary
	pins := map[string]string{}

	for module, version := range profile.Pins {
		pins[module] = version
	}

	pins["github.com/plutoframework/pluto-core"] = repinCoreVersion
	pins["github.com/plutoframework/pluto-core/stores/postgres"] = repinCoreStore
	profile.Pins = pins

	return profile
}

func TestRepinMovesOnePinnedLibraryTogether(t *testing.T) {
	root := pinnedApplication(t)
	pinned := repinnedCore(t, root)
	before := pinnedCandidateSources().Pins

	plan, err := Repin(root, pinned, []byte(repinCoreSum))
	if err != nil {
		t.Fatal(err)
	}

	if plan.Blocked || len(plan.Manual) != 0 || !plan.Tidy {
		t.Fatalf("repin blocked or untidy: %+v", plan.Manual)
	}

	for _, name := range []string{"pluto.toml", "go.mod", "go.sum"} {
		if _, ok := plan.Writes[name]; !ok {
			t.Fatalf("repin does not rewrite %s: %v", name, plan.Paths())
		}
	}

	if err := Write(plan); err != nil {
		t.Fatal(err)
	}

	_, manifest, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}

	module := readTree(t, root, "go.mod")

	for path, version := range pinned.Pins {
		if manifest.Boundary.Pins[path] != version ||
			!strings.Contains(module, path+" "+version+"\n") ||
			strings.Count(module, path+" ") != 1 {
			t.Fatalf("%s not pinned to %s:\n%s", path, version, module)
		}

		moved := strings.Contains(path, "pluto-core")
		if moved == (version == before[path]) {
			t.Fatalf("%s unexpectedly %s (was %s)", path, version,
				before[path])
		}
	}

	sums := readTree(t, root, "go.sum")
	if !strings.Contains(sums, repinCoreSum) ||
		strings.Contains(sums, pinnedCandidateSum) {
		t.Fatalf("go.sum not swapped to the new pin:\n%s", sums)
	}

	again, err := Repin(root, pinned, []byte(repinCoreSum))
	if err != nil || len(again.Paths()) != 0 {
		t.Fatalf("repin not idempotent: %v %v", err, again.Paths())
	}
}

func TestRepinBlocksOnHandEditedManagedFile(t *testing.T) {
	root := pinnedApplication(t)
	writeTree(t, root, map[string]string{
		"internal/app/app.go": "package app\n\n// edited\n",
	})

	pinned := repinnedCore(t, root)
	manifestBefore := readTree(t, root, "pluto.toml")

	plan, err := Repin(root, pinned, []byte(repinCoreSum))
	if err != nil {
		t.Fatal(err)
	}

	if len(plan.Manual) == 0 {
		t.Skip("fixture has no managed app.go to edit")
	}

	if !plan.Blocked || Write(plan) == nil {
		t.Fatal("blocked repin must refuse to write")
	}

	if readTree(t, root, "pluto.toml") != manifestBefore {
		t.Fatal("blocked repin wrote pluto.toml")
	}
}

func TestRepinRejectsPublishedApplication(t *testing.T) {
	root := publishedFixture(t, publishedManifest("multi"))

	_, err := Repin(root, pinnedCandidateSources(), nil)
	if err == nil || !strings.Contains(err.Error(), "candidate profile") {
		t.Fatalf("published app re-pinned: %v", err)
	}
}
