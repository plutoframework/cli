package project

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCandidateFactoryIsRootPlusOneShardPerGroup(t *testing.T) {
	m := tenantJobFixture(t)

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := files[CandidateLegacyFactory]; ok {
		t.Fatalf("the single-file factory is still rendered")
	}

	root := string(files[candidateRuntimeFile])
	for _, want := range []string{
		"type CandidateOperations struct",
		"type CandidateRuntime struct",
		"func NewCandidateRuntime(",
		"buildCandidateOrgsOperations(build)",
	} {
		if !strings.Contains(root, want) {
			t.Errorf("root factory lacks %q:\n%s", want, root)
		}
	}

	if strings.Contains(root, "NewAttemptLimiter") {
		t.Errorf("per-group wiring stayed in the root factory:\n%s", root)
	}

	groups := candidateOperationGroups(m.Operations)
	if len(groups) < 2 {
		t.Fatalf("fixture needs several groups, has %v", groups)
	}

	paths, err := CandidateManagedPaths(m)
	if err != nil {
		t.Fatal(err)
	}

	for _, group := range groups {
		path := candidateShardPath(group)

		shard, ok := files[string(path)]
		if !ok || !paths[path] {
			t.Fatalf("group %s has no managed shard %s", group, path)
		}

		if !strings.Contains(
			string(shard),
			"func "+candidateBuilderName(group)+"(",
		) {
			t.Errorf("shard %s lacks its builder:\n%s", path, shard)
		}
	}
}

func TestCandidateShardLimitNamesGroupAndPath(t *testing.T) {
	path := candidateShardPath("orgs")
	source := []byte(strings.Repeat("\n", 1001))

	err := checkCandidateShard(path, source)
	if err == nil || !strings.Contains(err.Error(), `"orgs"`) ||
		!strings.Contains(err.Error(), path) {
		t.Fatalf("oversized shard: %v", err)
	}

	if _, err := Apply(
		t.TempDir(),
		map[string][]byte{path: source},
		nil,
		true,
	); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("apply accepted an oversized shard: %v", err)
	}

	if err := checkCandidateShard(path, []byte("package app\n")); err != nil {
		t.Fatal(err)
	}

	if err := checkCandidateShard(candidateRuntimeFile, source); err != nil {
		t.Fatalf("the root factory is not a shard: %v", err)
	}
}

func TestCandidateShardPathsAreFactories(t *testing.T) {
	for path, want := range map[string]bool{
		candidateRuntimeFile:                               true,
		"internal/app/candidate_operations_orgs_gen.go":    true,
		CandidateLegacyFactory:                             false,
		"internal/app/candidate_operations_a/b_gen.go":     false,
		"internal/app/candidate_device_gen.go":             false,
		"internal/app/other/candidate_operations_x_gen.go": false,
	} {
		if got := isCandidateFactory(path); got != want {
			t.Errorf("isCandidateFactory(%s) = %v", path, got)
		}
	}
}

func TestLegacyFactoryIsRetiredOnlyWhenRecognized(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, CandidateLegacyFactory)
	source := []byte("package app\n")

	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, found, err := legacyFactoryPath(root, Lock{}); err != nil || found {
		t.Fatalf("no legacy file: %v %v", found, err)
	}

	if err := os.WriteFile(legacy, source, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := legacyFactoryPath(root, Lock{}); err == nil {
		t.Fatal("an unrecognized legacy factory was accepted")
	}

	if _, err := Apply(
		root,
		map[string][]byte{candidateRuntimeFile: source},
		nil,
		true,
	); err == nil {
		t.Fatal("apply wrote beside an unrecognized legacy factory")
	}

	lock := Lock{CandidateLegacyFactory: SourceDigest(
		CandidateLegacyFactory,
		source,
	)}

	path, found, err := legacyFactoryPath(root, lock)
	if err != nil || !found || path != legacy {
		t.Fatalf("recognized legacy factory: %q %v %v", path, found, err)
	}
}

// largeFactoryFixture declares enough authored write endpoints in one group
// that the single-file factory of earlier versions exceeded the line limit.
func largeFactoryFixture(t *testing.T, count int) Manifest {
	t.Helper()

	m := writeEndpointFixture(t, "required")
	base := m.Operations[len(m.Operations)-1]
	endpoint := m.Endpoints[len(m.Endpoints)-1]

	for index := 0; index < count; index++ {
		action := fmt.Sprintf("Note%c%c", 'A'+index/26, 'A'+index%26)

		operation := base
		operation.Action = action
		m.Operations = append(m.Operations, operation)

		route := endpoint
		route.Action = action
		route.Operation = "audit." + action
		route.Name = action
		route.Path = "/api/audit/" + strings.ToLower(action)
		m.Endpoints = append(m.Endpoints, route)
	}

	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}

	return m
}

func lineCount(source []byte) int {
	return bytes.Count(source, []byte("\n"))
}

func TestLargeCandidatePassesBoundariesAfterSharding(t *testing.T) {
	m := largeFactoryFixture(t, 22)

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	total := 0

	for _, path := range candidateFactoryPaths(m.Operations) {
		source, ok := files[path]
		if !ok {
			t.Fatalf("factory file %s is not rendered", path)
		}

		if lines := lineCount(source); lines > candidateShardLimit {
			t.Errorf("%s has %d lines", path, lines)
		}

		total += lineCount(source)
	}

	if total <= candidateShardLimit {
		t.Fatalf("fixture is too small: %d factory lines", total)
	}

	for path, source := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(full, source, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	metadata, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}

	for _, diagnostic := range inspectEntryBoundaries(root, metadata) {
		t.Errorf("entry boundary: %+v", diagnostic)
	}

	diagnostics, _ := inspectCandidateBoundaries(
		root,
		m.Project.Module,
		metadata,
	)
	for _, diagnostic := range diagnostics {
		if isCandidateFactory(diagnostic.File) {
			t.Errorf("candidate boundary: %+v", diagnostic)
		}
	}
}

func TestOversizedGroupFailsGenerationNamingShard(t *testing.T) {
	m := largeFactoryFixture(t, 400)

	_, err := candidateManaged(m)
	if err == nil {
		t.Fatal("a group far over the limit generated")
	}

	for _, want := range []string{`"audit"`, candidateShardPath("audit")} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %s: %v", want, err)
		}
	}
}

func TestApplyDropsLegacyFactoryFromLock(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, CandidateLegacyFactory)
	source := []byte("package app\n")

	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(legacy, source, 0o644); err != nil {
		t.Fatal(err)
	}

	lock := Lock{CandidateLegacyFactory: SourceDigest(
		CandidateLegacyFactory,
		source,
	)}

	lockFile := filepath.Join(root, LockPath)
	if err := os.MkdirAll(filepath.Dir(lockFile), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(lockFile, lock.Render(), 0o644); err != nil {
		t.Fatal(err)
	}

	metadata, err := Encode(tenantJobFixture(t))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := Apply(
		root,
		map[string][]byte{
			"pluto.toml":         metadata,
			candidateRuntimeFile: []byte("package app\n"),
		},
		nil,
		false,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy factory remains: %v", err)
	}

	after, _, err := ReadLock(root)
	if err != nil {
		t.Fatal(err)
	}

	if _, stale := after[CandidateLegacyFactory]; stale {
		t.Fatalf("the lock still records the retired factory: %v", after)
	}
}

// TestCandidateFactoryFilesUseEveryImport parses each rendered factory file
// and requires every import to be referenced by an unresolved identifier. A
// parameter that shadows a package makes the import unused, which Go rejects.
func TestCandidateFactoryFilesUseEveryImport(t *testing.T) {
	fixtures := map[string]Manifest{
		"tenant jobs":  tenantJobFixture(t),
		"seams":        generatableSeamFixture(t),
		"device":       deviceFixture(t),
		"machine":      machineFixture(t),
		"system":       systemFixture(t),
		"large single": largeFactoryFixture(t, 22),
		"jobs":         manifestContractFixture(t),
	}

	for name, m := range fixtures {
		t.Run(name, func(t *testing.T) {
			files, err := candidateManaged(m)
			if err != nil {
				t.Fatal(err)
			}

			for _, factory := range candidateFactoryPaths(m.Operations) {
				source, ok := files[factory]
				if !ok {
					t.Fatalf("factory file %s is not rendered", factory)
				}

				assertImportsUsed(t, factory, source)
			}
		})
	}
}

func assertImportsUsed(t *testing.T, file string, source []byte) {
	t.Helper()

	parsed, err := parser.ParseFile(
		token.NewFileSet(),
		file,
		source,
		parser.ParseComments,
	)
	if err != nil {
		t.Fatalf("%s does not parse: %v\n%s", file, err, source)
	}

	used := map[string]bool{}
	for _, identifier := range parsed.Unresolved {
		used[identifier.Name] = true
	}

	for _, spec := range parsed.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			t.Fatal(err)
		}

		local := path.Base(importPath)
		if strings.HasPrefix(local, "v") && len(local) < 4 {
			local = path.Base(path.Dir(importPath))
		}

		if spec.Name != nil {
			local = spec.Name.Name
		}

		if local == "_" || local == "." {
			continue
		}

		if !used[local] {
			t.Errorf("%s imports %q but never uses it", file, importPath)
		}
	}
}

// TestCandidateRootCallsOnlyDeclaredGroupFunctions renders a manifest whose
// jobs sit in a group that declares no operations, and requires every
// per-group function the root factory calls to be declared in some rendered
// factory file.
func TestCandidateRootCallsOnlyDeclaredGroupFunctions(t *testing.T) {
	m := manifestContractFixture(t)
	m.Boundary.Mode = "candidate"

	crossGroup := false

	for _, job := range m.Jobs {
		operation, ok := m.Operation(job.Operation)
		if ok && operation.Group != job.Group {
			crossGroup = true
		}
	}

	if !crossGroup {
		t.Fatal("fixture needs a job outside its operation group")
	}

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	declared := map[string]bool{}

	for _, factory := range candidateFactoryPaths(m.Operations) {
		source, ok := files[factory]
		if !ok {
			t.Fatalf("factory file %s is not rendered", factory)
		}

		assertImportsUsed(t, factory, source)

		parsed, err := parser.ParseFile(
			token.NewFileSet(),
			factory,
			source,
			0,
		)
		if err != nil {
			t.Fatalf("%s does not parse: %v", factory, err)
		}

		for _, declaration := range parsed.Decls {
			if function, ok := declaration.(*ast.FuncDecl); ok {
				declared[function.Name.Name] = true
			}
		}
	}

	parsed, err := parser.ParseFile(
		token.NewFileSet(),
		candidateRuntimeFile,
		files[candidateRuntimeFile],
		0,
	)
	if err != nil {
		t.Fatal(err)
	}

	prefixes := []string{
		"buildCandidate",
		"registerCandidate",
		"bindCandidate",
		"scheduleCandidate",
	}
	called := 0

	ast.Inspect(parsed, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}

		name, ok := call.Fun.(*ast.Ident)
		if !ok {
			return true
		}

		for _, prefix := range prefixes {
			if strings.HasPrefix(name.Name, prefix) {
				called++

				if !declared[name.Name] {
					t.Errorf("root calls undeclared %s", name.Name)
				}
			}
		}

		return true
	})

	if called == 0 {
		t.Fatal("root calls no per-group function")
	}

	if !declared["bindCandidateSalesHandlers"] {
		t.Errorf("jobs are not bound in the shard of their operation group")
	}
}

// TestCandidateSharedDependenciesAreBuiltOnce requires authored adapters and
// the machine verifier and enroller to be constructed in the root factory
// only, so every group reaches the same instances.
func TestCandidateSharedDependenciesAreBuiltOnce(t *testing.T) {
	fixtures := map[string]struct {
		manifest Manifest
		wants    []string
	}{
		"tenant jobs": {
			manifest: tenantJobFixture(t),
			wants:    []string{"NewAuthoredAdapters(pool)"},
		},
		"machine": {
			manifest: machineFixture(t),
			wants: []string{
				"machineauth.NewVerifier(pool)",
				"machineauth.NewEnroller(pool)",
			},
		},
	}

	for name, fixture := range fixtures {
		t.Run(name, func(t *testing.T) {
			files, err := candidateManaged(fixture.manifest)
			if err != nil {
				t.Fatal(err)
			}

			for _, want := range fixture.wants {
				built := 0

				for _, factory := range candidateFactoryPaths(
					fixture.manifest.Operations,
				) {
					count := strings.Count(string(files[factory]), want)
					built += count

					if count > 0 && factory != candidateRuntimeFile {
						t.Errorf("%s builds %s", factory, want)
					}
				}

				if built != 1 {
					t.Errorf("%s is built %d times, want once", want, built)
				}
			}
		})
	}
}
