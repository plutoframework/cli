package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/plutoframework/cli/internal/project"
)

// tenantOIDCArgs selects the candidate libraries: exact pushed revisions when
// PLUTO_CLI_CANDIDATE_PINS=1, otherwise explicit local checkouts. Either way
// the per-tenant OIDC modules are bound, so the checkout or the pins must
// contain the tenant provider, tenant policy and sign-in gate APIs.
func tenantOIDCArgs(t *testing.T) (args []string, pinned bool) {
	t.Helper()

	if os.Getenv("PLUTO_CLI_CANDIDATE_PINS") == "1" {
		return candidateRevisionArgs(t), true
	}

	if os.Getenv("PLUTO_CLI_CANDIDATE_PROFILE") != "1" {
		t.Skip("explicit candidate profile disabled")
	}

	for _, name := range []string{"AUTH", "RBAC", "CORE", "JOBS"} {
		source := os.Getenv("PLUTO_CLI_CANDIDATE_" + name + "_SOURCE")
		if source == "" {
			t.Fatal("missing explicit candidate source", name)
		}

		args = append(
			args,
			"--candidate-"+strings.ToLower(name)+"-source",
			source,
		)
	}

	return args, false
}

// A fresh candidate application declares [auth.tenant_oidc] with a blueprint.
// The generators, the proposed migrations, the canonical checks and a real
// Postgres prove per-tenant sign-in against a fake TLS OIDC provider, the
// RBAC-gated audited administration, the SSO-required password gate and the
// exempt break-glass subject, through the real HTTP handlers.
func TestCandidateTenantOIDCEndToEnd(t *testing.T) {
	sources, pinned := tenantOIDCArgs(t)

	if os.Getenv("PLUTO_CLI_TEST_DATABASE_URL") == "" {
		t.Fatal("the tenant OIDC end-to-end test requires " +
			"PLUTO_CLI_TEST_DATABASE_URL")
	}

	// t.Setenv forbids parallel tests, so only the pinned lane runs alone.
	if pinned {
		t.Setenv("GOFLAGS", "-mod=mod")
	} else {
		t.Parallel()
	}

	root := temporary(t)

	mustInvoke(t, root, append([]string{
		"--no-input", "init", ".",
		"--name", "tenantapp",
		"--module", "example.test/tenantapp",
		"--env-prefix", "TENANTAPP_",
		"--multi-tenant", "--local-credentials",
		"--no-mise", "--no-fnox", "--no-docker",
		"--boundary-profile", "candidate",
		"--candidate-tenant-oidc",
	}, sources...)...)

	for _, path := range []string{
		"internal/app/candidate_tenantoidc_gen.go",
		"internal/paths/tenantoidc.go",
	} {
		if _, err := os.Stat(filepath.Join(root, path)); err == nil {
			t.Fatalf("tenant OIDC generated without a declaration: %s", path)
		}
	}

	// Until the declaration exists the project is an ordinary candidate
	// project: the optional OIDC module bindings written by the flag neither
	// fail the architecture check nor an unrelated blueprint.
	if report := project.InspectArchitecture(root); !report.Passed {
		t.Fatalf("undeclared tenant OIDC architecture: %+v",
			report.Diagnostics)
	}

	writeSeam(t, root, "plain-blueprint.toml", `[[roles]]
id = "auditor"
name = "Auditor"
description = "Reads audit records."
permissions = []
`)
	mustInvoke(t, root, "--no-input", "add", "blueprint", "--dry-run",
		"--file", filepath.Join(root, "plain-blueprint.toml"))

	blueprint, err := os.ReadFile(
		filepath.Join("testdata", "tenantoidc", "blueprint.toml"),
	)
	if err != nil {
		t.Fatal(err)
	}

	writeSeam(t, root, "tenant-blueprint.toml", string(blueprint))
	mustInvoke(t, root, "--no-input", "add", "blueprint", "--file",
		filepath.Join(root, "tenant-blueprint.toml"))

	for _, path := range []string{
		"internal/app/candidate_tenantoidc_gen.go",
		"internal/paths/tenantoidc.go",
		"internal/config/tenantoidc.go",
	} {
		if _, err := os.Stat(filepath.Join(root, path)); err != nil {
			t.Fatalf("tenant OIDC generation did not create %s: %v", path, err)
		}
	}

	for _, pattern := range []string{
		"db/migrations/*_oidc_providers.sql",
		"db/migrations/*_tenant_policies.sql",
	} {
		matches, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil || len(matches) != 1 {
			t.Fatalf("expected one proposed migration %s: %v %v",
				pattern, matches, err)
		}
	}

	external(t, root, "go", "mod", "tidy")
	mustInvoke(t, root, "fmt")
	mustInvoke(t, root, "openapi")

	if report := project.InspectArchitecture(root); !report.Passed {
		t.Fatalf("tenant OIDC architecture: %+v", report.Diagnostics)
	}

	mustInvoke(t, root, "vet")
	lintCandidateManaged(t, root)

	openapi, err := os.ReadFile(filepath.Join(root, "openapi/openapi.json"))
	if err != nil || !bytes.Contains(openapi, []byte("/sso/provider")) ||
		!bytes.Contains(openapi, []byte("/sso/policy")) {
		t.Fatalf("OpenAPI does not describe the administration: %v", err)
	}

	seam, err := os.ReadFile(
		filepath.Join(
			root,
			filepath.FromSlash(project.CandidateCredentialSeam),
		),
	)
	if err != nil {
		t.Fatal(err)
	}

	assertTenantOIDCSeamRestricted(t, root, seam)

	fixture, err := os.ReadFile(
		filepath.Join("testdata", "candidate_tenantoidc_runtime.go.tmpl"),
	)
	if err != nil {
		t.Fatal(err)
	}

	writeSeam(
		t,
		root,
		"internal/app/candidate_tenantoidc_runtime_test.go",
		string(fixture),
	)

	output := external(
		t,
		root,
		"go",
		"test",
		"-race",
		"-json",
		"-count=1",
		"-run",
		"^TestCandidateTenant",
		"./internal/app",
	)
	assertCandidateCaseNames(
		t,
		output,
		"TestCandidateTenantOIDCSignIn",
		"TestCandidateTenantSSORequiredGate",
		"TestCandidateTenantOIDCRequiresKeys",
	)
}

// The authored seam may name the OIDC audit event types and nothing else of
// the OIDC modules: it can neither start a sign-in nor reach a store.
func assertTenantOIDCSeamRestricted(t *testing.T, root string, seam []byte) {
	t.Helper()

	path := filepath.Join(
		root,
		filepath.FromSlash(project.CandidateCredentialSeam),
	)

	for _, forbidden := range []string{
		"github.com/plutoframework/pluto-auth/methods/oidc/oidchttp",
		"github.com/plutoframework/pluto-auth/stores/postgres/oidc",
		"example.test/tenantapp/internal/storage/identity",
	} {
		forged := bytes.Replace(
			seam,
			[]byte("import (\n"),
			[]byte("import (\n\t_ \""+forbidden+"\"\n"),
			1,
		)

		if bytes.Equal(forged, seam) {
			t.Fatal("seam fixture shape changed")
		}

		if err := os.WriteFile(path, forged, 0o644); err != nil {
			t.Fatal(err)
		}

		rejected := false

		report := project.InspectArchitecture(root)

		for _, diagnostic := range report.Diagnostics {
			rejected = rejected || diagnostic.ID == "ARCH609"
		}

		if !rejected {
			t.Fatalf("seam import of %s accepted", forbidden)
		}
	}

	if err := os.WriteFile(path, seam, 0o644); err != nil {
		t.Fatal(err)
	}

	if report := project.InspectArchitecture(root); !report.Passed {
		t.Fatalf("restored seam rejected: %+v", report.Diagnostics)
	}
}

// A blueprint may add per-tenant OIDC to an application that already declares
// device authorization or auth events, but never replaces a declaration.
func TestMergeBlueprintAuth(t *testing.T) {
	tenant := &project.AuthSection{TenantOIDC: &project.AuthTenantOIDC{}}
	device := &project.AuthSection{Device: &project.AuthDevice{}}

	merged, err := mergeBlueprintAuth(nil, tenant)
	if err != nil || merged != tenant {
		t.Fatalf("a first declaration was not taken: %v", err)
	}

	merged, err = mergeBlueprintAuth(device, tenant)
	if err != nil || merged.Device == nil || merged.TenantOIDC == nil {
		t.Fatalf("tenant OIDC did not join the section: %+v %v", merged, err)
	}

	if device.TenantOIDC != nil {
		t.Fatal("the existing section was modified in place")
	}

	for name, test := range map[string]struct {
		current, added *project.AuthSection
	}{
		"tenant OIDC twice": {tenant, tenant},
		"device over events": {
			&project.AuthSection{Events: &project.AuthEvents{}},
			device,
		},
		"tenant with events": {
			device,
			&project.AuthSection{
				Events:     &project.AuthEvents{},
				TenantOIDC: &project.AuthTenantOIDC{},
			},
		},
	} {
		if _, err := mergeBlueprintAuth(test.current, test.added); err == nil {
			t.Fatalf("%s replaced a declaration", name)
		}
	}
}

// The tenant OIDC module request is a direct, candidate-only choice.
func TestTenantOIDCRevisionFlagIsDirectOnly(t *testing.T) {
	root := temporary(t)

	output, err := invoke(
		t,
		root,
		"--no-input", "init", ".", "--name", "tenants",
		"--multi-tenant", "--candidate-tenant-oidc",
		"--no-mise", "--no-fnox", "--no-docker",
	)
	if err == nil {
		t.Fatalf("tenant OIDC modules bound to the published profile:\n%s",
			output)
	}

	entries, readErr := os.ReadDir(root)
	if readErr != nil || len(entries) != 0 {
		t.Fatalf("files written for an invalid request: %v", entries)
	}

	if !directWizardFlag("candidate-tenant-oidc") {
		t.Fatal("the wizard would discard --candidate-tenant-oidc")
	}
}
