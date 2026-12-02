package project

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func writeRendered(t *testing.T, root string, files map[string][]byte) {
	t.Helper()

	for path, source := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(full, source, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestApplyLocksRootAndEveryShard applies the large fixture and reads the
// managed lock back from disk.
func TestApplyLocksRootAndEveryShard(t *testing.T) {
	m := largeFactoryFixture(t, 22)

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	metadata, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}

	files["pluto.toml"] = metadata
	root := t.TempDir()

	if _, err := Apply(root, files, nil, false); err != nil {
		t.Fatal(err)
	}

	lock, ok, err := ReadLock(root)
	if err != nil || !ok {
		t.Fatalf("lock after apply: %v %v", ok, err)
	}

	paths := candidateFactoryPaths(m.Operations)
	if len(paths) < 3 {
		t.Fatalf("fixture has too few factory files: %v", paths)
	}

	for _, path := range paths {
		current, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}

		if _, recorded := lock[path]; !recorded {
			t.Errorf("lock does not record %s", path)
		}

		if !lock.Matches(path, current) {
			t.Errorf("lock entry of %s does not match the file", path)
		}
	}

	if _, legacy := lock[CandidateLegacyFactory]; legacy {
		t.Errorf("lock records the single-file factory")
	}
}

// TestWorkerExceptionCoversShardsBindingHandlers renders jobs whose shard
// references jobs.Handler, then requires the entry boundary to accept the
// managed shard and still refuse the same source in an authored file.
func TestWorkerExceptionCoversShardsBindingHandlers(t *testing.T) {
	m := manifestContractFixture(t)
	m.Boundary.Mode = "candidate"

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	metadata, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	writeRendered(t, root, files)

	shard := ""

	for _, path := range candidateFactoryPaths(m.Operations) {
		if path != candidateRuntimeFile &&
			strings.Contains(string(files[path]), "jobs.Handler") {
			shard = path
		}
	}

	if shard == "" {
		t.Fatal("no shard references jobs.Handler")
	}

	for _, diagnostic := range inspectEntryBoundaries(root, metadata) {
		t.Errorf("entry boundary: %+v", diagnostic)
	}

	copied := "internal/app/copied.go"
	writeRendered(t, root, map[string][]byte{copied: files[shard]})

	found := false

	for _, diagnostic := range inspectEntryBoundaries(root, metadata) {
		if diagnostic.File == copied && diagnostic.ID == "ARCH211" {
			found = true
		}

		if diagnostic.File == shard {
			t.Errorf("shard refused: %+v", diagnostic)
		}
	}

	if !found {
		t.Errorf("an authored copy of %s was accepted", shard)
	}
}

// TestHandEditedShardIsRefused edits every factory file in turn and requires
// the generated-contract comparison to name it.
func TestHandEditedShardIsRefused(t *testing.T) {
	m := largeFactoryFixture(t, 3)

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	metadata, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}

	files["pluto.toml"] = metadata
	root := t.TempDir()
	writeRendered(t, root, map[string][]byte{
		"go.mod": []byte("module " + m.Project.Module + "\n"),
	})

	if _, err := Apply(root, files, nil, false); err != nil {
		t.Fatal(err)
	}

	// The comparison of managed files runs before the architecture checks,
	// which need a complete project; only the comparison is of interest here.
	err = Contracts(root, m)
	if err != nil && strings.Contains(err.Error(), "generated contract") {
		t.Fatalf("untouched project: %v", err)
	}

	for _, path := range candidateFactoryPaths(m.Operations) {
		full := filepath.Join(root, path)

		original, err := os.ReadFile(full)
		if err != nil {
			t.Fatal(err)
		}

		edited := append(
			append([]byte{}, original...),
			[]byte("\nfunc handEdited() {}\n")...,
		)
		if err := os.WriteFile(full, edited, 0o644); err != nil {
			t.Fatal(err)
		}

		err = Contracts(root, m)
		if err == nil || !strings.Contains(err.Error(), path) ||
			!strings.Contains(err.Error(), "generated contract differs") {
			t.Errorf("hand edit of %s: %v", path, err)
		}

		if err := os.WriteFile(full, original, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// nameVersionedImports gives imports whose last element is a major version
// the package name go/types cannot guess from the path of a stubbed import.
func nameVersionedImports(tree *ast.File) {
	for _, spec := range tree.Imports {
		if spec.Name != nil {
			continue
		}

		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}

		last := path.Base(importPath)
		if strings.HasPrefix(last, "v") && len(last) < 4 {
			spec.Name = ast.NewIdent(path.Base(path.Dir(importPath)))
		}
	}
}

var errStubImport = errors.New("framework imports are stubbed")

type stubImporter struct{}

func (stubImporter) Import(path string) (*types.Package, error) {
	return nil, errStubImport
}

// TestRenderedFactoryTypeChecks type-checks the rendered root and shards as
// one package. Imports resolve to nothing, which go/types tolerates silently
// for qualified names, so what is left to report is every name the factory
// takes from its own package or from a qualifier missing in its import list,
// plus unused imports and variables, redeclarations and call arity of
// functions declared in the package.
func TestRenderedFactoryTypeChecks(t *testing.T) {
	fixtures := map[string]Manifest{
		"tenant jobs": tenantJobFixture(t),
		"seams":       generatableSeamFixture(t),
		"device":      deviceFixture(t),
		"machine":     machineFixture(t),
		"system":      systemFixture(t),
		"large":       largeFactoryFixture(t, 22),
		"jobs":        manifestContractFixture(t),
		"delivery":    deliveryFixture(t),
	}

	for name, m := range fixtures {
		t.Run(name, func(t *testing.T) {
			m.Boundary.Mode = "candidate"

			files, err := candidateManaged(m)
			if err != nil {
				t.Fatal(err)
			}

			set := token.NewFileSet()
			parsed := []*ast.File{}

			adapters, err := candidateAdapterFiles(m)
			if err != nil {
				t.Fatal(err)
			}

			for path, source := range adapters {
				files[path] = source
			}

			names := []string{}

			for path := range files {
				if path != "internal/app/"+filepath.Base(path) ||
					!strings.HasSuffix(path, ".go") ||
					strings.HasSuffix(path, "_test.go") {
					continue
				}

				names = append(names, path)
			}

			sort.Strings(names)

			for _, path := range names {
				tree, err := parser.ParseFile(set, path, files[path], 0)
				if err != nil {
					t.Fatalf("%s does not parse: %v", path, err)
				}

				nameVersionedImports(tree)

				parsed = append(parsed, tree)
			}

			factory := map[string]bool{}
			for _, path := range candidateFactoryPaths(m.Operations) {
				factory[path] = true
			}

			config := types.Config{
				Importer: stubImporter{},
				Error: func(err error) {
					if !strings.Contains(err.Error(), errStubImport.Error()) &&
						factory[strings.SplitN(err.Error(), ":", 2)[0]] {
						t.Errorf("type check: %v", err)
					}
				},
			}

			_, _ = config.Check("app", set, parsed, nil)
		})
	}
}
