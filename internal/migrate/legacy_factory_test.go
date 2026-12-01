package migrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/plutoframework/cli/internal/project"
)

// legacyFactoryFixture is a candidate application whose lock still records
// the single-file factory an earlier CLI generated.
func legacyFactoryFixture(t *testing.T, content string) string {
	t.Helper()

	manifest := publishedManifest("multi")
	manifest.Boundary = candidateSources(t)
	manifest.Boundary.Mode = ProfileCandidate

	files, err := project.InitialFiles(manifest)
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	if _, err := project.Apply(root, files, nil, false); err != nil {
		t.Fatal(err)
	}

	name := project.CandidateLegacyFactory
	writeTree(t, root, map[string]string{name: "package app\n"})

	lock, _, err := project.ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}

	lock[name] = project.SourceDigest(name, []byte("package app\n"))

	if err := os.WriteFile(
		filepath.Join(root, project.LockPath),
		lock.Render(),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	writeTree(t, root, map[string]string{name: content})

	return root
}

func TestGenerateRetiresTheSingleFileFactory(t *testing.T) {
	root := legacyFactoryFixture(t, "package app\n")

	plan, err := Generate(root)
	if err != nil {
		t.Fatal(err)
	}

	if plan.Blocked || len(plan.Manual) != 0 {
		t.Fatalf("regeneration needs no manual step: %+v", plan.Manual)
	}

	if !plan.Deletes[project.CandidateLegacyFactory] {
		t.Fatalf("the single-file factory is kept: %+v", plan.Deletes)
	}

	if err := Write(plan); err != nil {
		t.Fatal(err)
	}

	if readTree(t, root, project.CandidateLegacyFactory) != "<missing>" {
		t.Fatal("the single-file factory remains after regeneration")
	}

	lock, _, err := project.ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := lock[project.CandidateLegacyFactory]; ok {
		t.Fatal("the lock still records the retired factory")
	}
}

func TestGenerateRefusesAnEditedSingleFileFactory(t *testing.T) {
	root := legacyFactoryFixture(t, "package app\n\nvar edited = 1\n")

	plan, err := Generate(root)
	if err != nil {
		t.Fatal(err)
	}

	if !plan.Blocked || plan.Deletes[project.CandidateLegacyFactory] {
		t.Fatalf("a hand-edited factory was deleted: %+v", plan)
	}

	found := false

	for _, item := range plan.Manual {
		found = found || (item.Path == project.CandidateLegacyFactory &&
			strings.Contains(item.Reason, "edited by hand"))
	}

	if !found {
		t.Fatalf("no hand-edit report: %+v", plan.Manual)
	}
}
