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

	wantPaths := []string{"go.mod", "go.sum", "pluto.toml"}
	if got := plan.Paths(); strings.Join(got, ",") !=
		strings.Join(wantPaths, ",") {
		t.Fatalf("repin touches %v, want only %v", got, wantPaths)
	}

	if err := Write(plan); err != nil {
		t.Fatal(err)
	}

	assertLockMatchesManaged(t, root)
	assertNoPinDrift(t, root)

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

// assertNoPinDrift fails when architecture inspection reports ARCH607, which
// means go.mod no longer matches [boundary.pins].
func assertNoPinDrift(t *testing.T, root string) {
	t.Helper()

	for _, diagnostic := range project.InspectArchitecture(root).Diagnostics {
		if diagnostic.ID == "ARCH607" {
			t.Fatalf("unexpected ARCH607: %s", diagnostic.Message)
		}
	}
}

func TestRepinPinsEditedAloneReportArch607(t *testing.T) {
	root := pinnedApplication(t)
	assertNoPinDrift(t, root)

	core := "github.com/plutoframework/pluto-core"
	old := pinnedCandidateSources().Pins[core]
	manifest := readTree(t, root, "pluto.toml")

	if !strings.Contains(manifest, old) {
		t.Fatalf("pluto.toml does not record %s:\n%s", old, manifest)
	}

	writeTree(t, root, map[string]string{
		"pluto.toml": strings.Replace(manifest, old, repinCoreVersion, 1),
	})

	for _, diagnostic := range project.InspectArchitecture(root).Diagnostics {
		if diagnostic.ID == "ARCH607" {
			return
		}
	}

	t.Fatal("hand-edited pin did not produce ARCH607")
}

func TestRepinBlocksOnHandEditedManagedFile(t *testing.T) {
	root := pinnedApplication(t)

	_, manifest, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}

	name := ""

	for _, candidate := range managedNames(t, manifest) {
		if strings.HasSuffix(candidate, ".go") {
			name = candidate

			break
		}
	}

	if name == "" {
		t.Fatal("candidate application has no managed Go file")
	}

	edited := olderRenderOf(name, []byte(readTree(t, root, name)))
	writeTree(t, root, map[string]string{name: string(edited)})

	pinned := repinnedCore(t, root)
	manifestBefore := readTree(t, root, "pluto.toml")

	plan, err := Repin(root, pinned, []byte(repinCoreSum))
	if err != nil {
		t.Fatal(err)
	}

	if len(plan.Manual) == 0 {
		t.Fatalf("hand edit of managed %s was not flagged", name)
	}

	if !plan.Blocked || Write(plan) == nil {
		t.Fatal("blocked repin must refuse to write")
	}

	if readTree(t, root, "pluto.toml") != manifestBefore {
		t.Fatal("blocked repin wrote pluto.toml")
	}
}

// assertLockMatchesManaged checks every candidate-managed file is still
// recorded, with its current digest, in the managed lock.
func assertLockMatchesManaged(t *testing.T, root string) {
	t.Helper()

	_, manifest, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}

	lock, found, err := project.ReadLock(root)
	if err != nil || !found {
		t.Fatalf("lock missing: found=%v err=%v", found, err)
	}

	for _, name := range managedNames(t, manifest) {
		if !lock.Matches(name, []byte(readTree(t, root, name))) {
			t.Errorf("%s no longer recorded in %s", name, project.LockPath)
		}
	}
}

func TestRepinKeepsManagedLockEntries(t *testing.T) {
	root := pinnedApplication(t)
	assertLockMatchesManaged(t, root)

	before := readTree(t, root, project.LockPath)
	pinned := repinnedCore(t, root)

	plan, err := Repin(root, pinned, []byte(repinCoreSum))
	if err != nil {
		t.Fatal(err)
	}

	if _, rewritten := plan.Writes[project.LockPath]; rewritten {
		t.Fatalf("repin rewrites the lock:\n%s", plan.Writes[project.LockPath])
	}

	if err := Write(plan); err != nil {
		t.Fatal(err)
	}

	if readTree(t, root, project.LockPath) != before {
		t.Fatal("repin changed the managed lock")
	}
}

func TestRepinRejectsPublishedApplication(t *testing.T) {
	root := publishedFixture(t, publishedManifest("multi"))

	_, err := Repin(root, pinnedCandidateSources(), nil)
	if err == nil || !strings.Contains(err.Error(), "candidate profile") {
		t.Fatalf("published app re-pinned: %v", err)
	}
}

// A re-pinned application that still carries the single-file factory an
// earlier CLI generated must retire it, as regeneration does.
func TestRepinRetiresTheSingleFileFactory(t *testing.T) {
	root := pinnedApplication(t)
	name := project.CandidateLegacyFactory

	writeTree(t, root, map[string]string{name: "package app\n"})

	lock, _, err := project.ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}

	lock[name] = project.SourceDigest(name, []byte("package app\n"))

	writeTree(t, root, map[string]string{
		project.LockPath: string(lock.Render()),
	})

	plan, err := Repin(root, repinnedCore(t, root), []byte(repinCoreSum))
	if err != nil {
		t.Fatal(err)
	}

	if plan.Blocked || len(plan.Manual) != 0 {
		t.Fatalf("repin needs no manual step: %+v", plan.Manual)
	}

	if !plan.Deletes[name] {
		t.Fatalf("the single-file factory is kept: %+v", plan.Deletes)
	}

	if err := Write(plan); err != nil {
		t.Fatal(err)
	}

	if readTree(t, root, name) != "<missing>" {
		t.Fatal("the single-file factory remains after the re-pin")
	}
}
