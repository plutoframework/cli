package project

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
)

// A manifest without the tenant OIDC declaration must render exactly what it
// rendered before the declaration existed. The digests in
// testdata/tenant_oidc_off_digests.txt cover every managed file of two
// fixtures. They were taken from a `git archive` of default branch commit
// 538da49, which has no tenant OIDC support: a candidate system with local
// credentials, and the device authorization fixture.
func TestTenantOIDCOffOutputIsByteIdentical(t *testing.T) {
	data, err := os.ReadFile("testdata/tenant_oidc_off_digests.txt")
	if err != nil {
		t.Fatal(err)
	}

	system := systemFixture(t)
	system.Boundary.Mode = "candidate"
	system.Capabilities.LocalCredentials = true

	fixtures := map[string]Manifest{
		"system": system,
		"device": deviceFixture(t),
	}

	rendered := map[string]map[string][]byte{}

	for name, m := range fixtures {
		if m.TenantOIDCOn() {
			t.Fatalf("fixture %s declares tenant OIDC", name)
		}

		files, err := candidateManaged(m)
		if err != nil {
			t.Fatal(err)
		}

		rendered[name] = files
	}

	want := map[string]map[string]bool{}
	checked := 0

	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			t.Fatalf("malformed golden line %q", line)
		}

		name, digest, path := fields[0], fields[1], fields[2]

		source, ok := rendered[name][path]
		if !ok {
			t.Fatalf("%s no longer renders %s", name, path)
		}

		got := fmt.Sprintf("%x", sha256.Sum256(source))
		if got != digest {
			t.Errorf(
				"%s %s changed without a tenant OIDC declaration",
				name,
				path,
			)
		}

		if want[name] == nil {
			want[name] = map[string]bool{}
		}

		want[name][path] = true
		checked++
	}

	for name, files := range rendered {
		for path := range files {
			if !want[name][path] {
				t.Errorf(
					"%s renders %s, absent from the golden file",
					name,
					path,
				)
			}
		}
	}

	if checked == 0 {
		t.Fatal("no golden digests were checked")
	}
}
