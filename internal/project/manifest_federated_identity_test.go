package project

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
)

// A manifest without the federated declaration must render exactly what it
// rendered before federated enrollment existed. The digests in
// testdata/non_federated_digests.txt were taken from the generator at the
// commit that preceded the feature, for the files whose templates the feature
// touches: the scope package, the composition and the machine files. They
// were reproduced from a `git archive` of base commit 4fd7aa7: rendering the
// same two fixtures there yields every line of the file. The composition
// lines are the root factory and the group shards of default branch commit
// b3fa938, which split the single factory file that 4fd7aa7 rendered.
func TestNonFederatedOutputIsByteIdentical(t *testing.T) {
	data, err := os.ReadFile("testdata/non_federated_digests.txt")
	if err != nil {
		t.Fatal(err)
	}

	fixtures := map[string]Manifest{
		"machine": machineFixture(t),
		"seams":   generatableSeamFixture(t),
	}

	rendered := map[string]map[string][]byte{}

	for name, m := range fixtures {
		if m.HasFederated() {
			t.Fatalf("fixture %s declares federated enrollment", name)
		}

		files, err := candidateManaged(m)
		if err != nil {
			t.Fatal(err)
		}

		for path := range files {
			if strings.Contains(path, "federated") {
				t.Fatalf("%s rendered federated file %s", name, path)
			}
		}

		rendered[name] = files
	}

	checked := 0

	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			t.Fatalf("malformed golden line %q", line)
		}

		name, want, path := fields[0], fields[1], fields[2]

		source, ok := rendered[name][path]
		if !ok {
			t.Fatalf("%s no longer renders %s", name, path)
		}

		got := fmt.Sprintf("%x", sha256.Sum256(source))
		if got != want {
			t.Errorf(
				"%s %s changed without a federated declaration",
				name,
				path,
			)
		}

		checked++
	}

	if checked == 0 {
		t.Fatal("no golden digests were checked")
	}
}
