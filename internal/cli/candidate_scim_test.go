package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/plutoframework/cli/internal/project"
)

// scimFile copies a SCIM fixture into the generated application.
func scimFile(t *testing.T, root, fixture, target string) {
	t.Helper()

	source, err := os.ReadFile(filepath.Join("testdata", "scim", fixture))
	if err != nil {
		t.Fatal(err)
	}

	writeSeam(t, root, target, string(source))
}

// scimApp generates a SCIM style user directory: a service principal
// provisions users with an integration token, and every route uses a custom
// wire profile. The directory is an in-memory adapter, so the generated tests
// need no database.
func scimApp(t *testing.T) string {
	t.Helper()

	if os.Getenv("PLUTO_CLI_CANDIDATE_PROFILE") != "1" {
		t.Skip("explicit local candidate profile disabled")
	}

	for _, name := range []string{"AUTH", "RBAC", "CORE", "JOBS"} {
		if os.Getenv("PLUTO_CLI_CANDIDATE_"+name+"_SOURCE") == "" {
			t.Fatal("missing explicit candidate source", name)
		}
	}

	// ARCH612 fails closed without sqlc, and so does this test.
	requireSQLC(t)

	root := temporary(t)

	args := []string{
		"--no-input", "init", ".",
		"--name", "scimapp",
		"--module", "example.test/scimapp",
		"--env-prefix", "SCIMAPP_",
		"--multi-tenant", "--local-credentials", "--oidc",
		"--no-mise", "--no-fnox", "--no-docker",
		"--boundary-profile", "candidate",
	}

	for _, name := range []string{"AUTH", "RBAC", "CORE", "JOBS"} {
		args = append(
			args,
			"--candidate-"+strings.ToLower(name)+"-source",
			os.Getenv("PLUTO_CLI_CANDIDATE_"+name+"_SOURCE"),
		)
	}

	mustInvoke(t, root, args...)

	scimFile(t, root, "blueprint.toml", "scim-blueprint.toml")
	mustInvoke(t, root, "--no-input", "add", "blueprint", "--file",
		filepath.Join(root, "scim-blueprint.toml"))

	for _, path := range []string{
		"db/migrations/091_integration_tokens.sql",
		"internal/access/service_gen.go",
		"internal/transport/wire_gen.go",
		"internal/logic/scim/listusers.go",
		"internal/logic/scimaudit/whoami.go",
		"internal/adapters/scim/store.go",
	} {
		if _, err := os.Stat(filepath.Join(root, path)); err != nil {
			t.Fatalf("blueprint did not create %s: %v", path, err)
		}
	}

	for fixture, target := range map[string]string{
		"rules.go.txt":  "internal/rules/scim/rules.go",
		"scim.go.txt":   "internal/logic/scim/scim.go",
		"list.go.txt":   "internal/logic/scim/listusers.go",
		"get.go.txt":    "internal/logic/scim/getuser.go",
		"create.go.txt": "internal/logic/scim/createuser.go",
		"patch.go.txt":  "internal/logic/scim/patchuser.go",
		"store.go.txt":  "internal/adapters/scim/store.go",
		"whoami.go.txt": "internal/logic/scimaudit/whoami.go",
	} {
		scimFile(t, root, fixture, target)
	}

	source, err := os.ReadFile("testdata/candidate_scim_runtime.go.tmpl")
	if err != nil {
		t.Fatal(err)
	}

	writeSeam(t, root, "internal/app/scim_wire_test.go", string(source))

	external(t, root, "go", "mod", "tidy")
	mustInvoke(t, root, "fmt")
	external(t, root, "go", "run", "./cmd/openapi")

	if report := project.InspectArchitecture(root); !report.Passed {
		t.Fatalf("scim architecture: %+v", report.Diagnostics)
	}

	mustInvoke(t, root, "vet")
	lintCandidateManaged(t, root)

	return root
}

func TestCandidateSCIMEndToEnd(t *testing.T) {
	root := scimApp(t)

	output := external(
		t, root, "go", "test", "-race", "-json", "-count=1",
		"-run", "^TestSCIM", "./internal/app",
	)
	assertCandidateCaseNames(
		t,
		output,
		"TestSCIMTokenSucceedsWithExactWire",
		"TestSCIMErrorResponsesAreAuthoredBytes",
		"TestSCIMRejectedCallersNeverReachAuthoredCode",
		"TestSCIMTenantBindingComesFromTheToken",
		"TestSCIMRoutesAreMarkedPerOperationAndPerGroup",
		"TestSCIMPrincipalHasExactlyItsRolePermissions",
		"TestSCIMWireBodyBoundAndHeadersStripped",
	)

	assertSCIMContract(t, root)
	assertSCIMNegatives(t, root, "example.test/scimapp/")
}

// assertSCIMContract checks the generated contract documents the token scheme
// and the custom wire, and that tokens never become user permissions.
func assertSCIMContract(t *testing.T, root string) {
	t.Helper()

	spec, err := os.ReadFile(filepath.Join(root, "openapi", "openapi.json"))
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"integrationToken", "x-pluto-integration", "x-pluto-wire",
	} {
		if !strings.Contains(string(spec), want) {
			t.Fatalf("openapi misses %s", want)
		}
	}

	roles, err := os.ReadFile(filepath.Join(root, "internal/access/roles.go"))
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(roles), "scim_service") {
		t.Fatal("the service role is not declared")
	}
}

func assertSCIMNegatives(t *testing.T, root, module string) {
	t.Helper()

	cases := []seamNegative{
		{
			name:  "forged service execution",
			check: "ARCH604",
			path:  "internal/logic/scim/forge.go",
			mutate: func(string) string {
				return "package scim\n\nimport \"" + module +
					"internal/scope\"\n\nfunc forge() scope.Execution {\n" +
					"\treturn scope.Execution{}\n}\n"
			},
		},
		{
			name:  "service bound outside its workflow",
			check: "ARCH603",
			path:  "internal/logic/scim/bind.go",
			mutate: func(string) string {
				return "package scim\n\nimport \"" + module +
					"internal/scope\"\n\nvar _ = scope.BindService\n"
			},
		},
		{
			name:  "authored code imports the service authorizer",
			check: "ARCH610",
			path:  "internal/logic/scim/access.go",
			mutate: func(string) string {
				return "package scim\n\nimport \"" + module +
					"internal/access\"\n\n" +
					"var _ = access.NewServiceAuthorizer\n"
			},
		},
	}

	runSystemNegatives(t, root, cases)
}
