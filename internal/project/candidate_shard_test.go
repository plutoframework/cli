package project

import (
	"os"
	"path/filepath"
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
