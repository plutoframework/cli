package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/plutoframework/cli/internal/project"
)

// federatedFile copies a federated fixture into the generated application.
func federatedFile(t *testing.T, root, fixture, target string) {
	t.Helper()

	source, err := os.ReadFile(filepath.Join("testdata", "federated", fixture))
	if err != nil {
		t.Fatal(err)
	}

	writeSeam(t, root, target, string(source))
}

// federatedApp generates the gwapp fixture of the machine test with a
// federated principal and the authored trust administration on top.
func federatedApp(t *testing.T) string {
	t.Helper()

	if os.Getenv("PLUTO_CLI_CANDIDATE_PROFILE") != "1" {
		t.Skip("explicit local candidate profile disabled")
	}

	for _, name := range []string{"AUTH", "RBAC", "CORE", "JOBS"} {
		if os.Getenv("PLUTO_CLI_CANDIDATE_"+name+"_SOURCE") == "" {
			t.Fatal("missing explicit candidate source", name)
		}
	}

	if os.Getenv("PLUTO_CLI_TEST_DATABASE_URL") == "" {
		t.Fatal("the federated end-to-end test requires " +
			"PLUTO_CLI_TEST_DATABASE_URL")
	}

	if _, err := exec.LookPath("sqlc"); err != nil {
		t.Fatal("sqlc is required:", err)
	}

	root := temporary(t)

	args := []string{
		"--no-input", "init", ".",
		"--name", "gwapp",
		"--module", "example.test/gwapp",
		"--env-prefix", "GWAPP_",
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

	federatedFile(t, root, "010_gateways.sql", "db/migrations/010_gateways.sql")
	machineFile(t, root, "gateways.sql", "db/queries/gateways/gateways.sql")
	federatedFile(t, root, "blueprint.toml", "federated-blueprint.toml")

	mustInvoke(t, root, "--no-input", "add", "blueprint", "--file",
		filepath.Join(root, "federated-blueprint.toml"))

	for _, path := range []string{
		"db/migrations/101_machine_identity.sql",
		"db/migrations/102_machine_federation.sql",
		"internal/storage/machineauth/machineauth_gen.go",
		"internal/storage/machineauth/federated_gen.go",
		"internal/storage/machineauth/federated_jwt_gen.go",
		"internal/adapters/gateways/store.go",
		"internal/logic/gateways/trustcreate.go",
	} {
		if _, err := os.Stat(filepath.Join(root, path)); err != nil {
			t.Fatalf("blueprint did not create %s: %v", path, err)
		}
	}

	machineFile(t, root, "rules.go.txt", "internal/rules/gateways/rules.go")
	machineFile(t, root, "create.go.txt", "internal/logic/gateways/create.go")
	machineFile(
		t, root, "heartbeat.go.txt", "internal/logic/gateways/heartbeat.go",
	)
	machineFile(t, root, "status.go.txt", "internal/logic/gateways/status.go")
	federatedFile(
		t, root, "trustcreate.go.txt", "internal/logic/gateways/trustcreate.go",
	)
	federatedFile(
		t, root, "trustlist.go.txt", "internal/logic/gateways/trustlist.go",
	)
	federatedFile(
		t, root, "trustdelete.go.txt", "internal/logic/gateways/trustdelete.go",
	)
	federatedFile(
		t, root, "store.go.txt", "internal/adapters/gateways/store.go",
	)

	external(t, root, "sqlc", "generate")
	external(t, root, "go", "mod", "tidy")
	mustInvoke(t, root, "fmt")
	external(t, root, "go", "run", "./cmd/openapi")
	external(t, root, "sqlc", "diff")

	if report := project.InspectArchitecture(root); !report.Passed {
		t.Fatalf("federated architecture: %+v", report.Diagnostics)
	}

	mustInvoke(t, root, "vet")
	lintCandidateManaged(t, root)

	return root
}

func TestCandidateFederatedEndToEnd(t *testing.T) {
	root := federatedApp(t)

	for target, fixture := range map[string]string{
		"internal/app/machine_runtime_test.go":   "candidate_machine_runtime",
		"internal/app/machine_helpers_test.go":   "candidate_machine_helpers",
		"internal/app/federated_runtime_test.go": "candidate_federated_runtime",
		"internal/app/federated_helpers_test.go": "candidate_federated_helpers",
	} {
		source, err := os.ReadFile("testdata/" + fixture + ".go.tmpl")
		if err != nil {
			t.Fatal(err)
		}

		writeSeam(t, root, target, string(source))
	}

	output := external(
		t, root, "go", "test", "-race", "-json", "-count=1",
		"-run",
		"^Test(Federated|MachineEnrollAndSign|MachineEnrollmentRejections|"+
			"MachineEnrollmentSingleUse)",
		"./internal/app",
	)
	assertCandidateCaseNames(
		t,
		output,
		"TestFederatedEnrollAndSign",
		"TestFederatedRejections",
		"TestFederatedTrustBelongsToItsTenant",
		"TestFederatedReplayIsGlobal",
		"TestFederatedSharedIssuerScale",
		"TestFederatedTrustDeletion",
		"TestFederatedKeyRotation",
		"TestFederatedKeySetStaleness",
		"TestFederatedEvents",
		"TestFederatedEnrollRateLimit",
		"TestFederatedTrustAdministration",
		"TestFederatedRowLevelBoundaries",
		"TestMachineEnrollAndSign",
		"TestMachineEnrollmentRejections",
		"TestMachineEnrollmentSingleUse",
	)

	assertFederatedNegatives(t, root, "example.test/gwapp/")
}

// assertFederatedNegatives mutates one file, expects the canonical inspection
// to report the named check, then restores it and expects a pass again.
func assertFederatedNegatives(t *testing.T, root, module string) {
	t.Helper()

	appendTo := func(extra string) func(string) string {
		return func(original string) string {
			return original + "\n" + extra
		}
	}

	runSystemNegatives(t, root, []seamNegative{
		{
			name:  "authored query sets the federated role",
			check: "ARCH612",
			path:  "db/queries/gateways/gateways.sql",
			mutate: appendTo("-- name: Promote :exec\n" +
				"UPDATE gateways SET role = 'admin'\n" +
				"WHERE org_id = @org_id AND id = @id;\n"),
		},
		{
			name:  "authored insert names the federated role",
			check: "ARCH612",
			path:  "db/queries/gateways/gateways.sql",
			mutate: appendTo("-- name: Forge :one\n" +
				"INSERT INTO gateways (org_id, id, name, role)\n" +
				"VALUES (@org_id, gen_random_uuid()::text, @name, 'viewer')\n" +
				"RETURNING id;\n"),
		},
		{
			name:  "authored query over the trust table",
			check: "ARCH612",
			path:  "db/queries/gateways/gateways.sql",
			mutate: appendTo("-- name: Peek :many\n" +
				"SELECT id FROM pluto_machine_trust;\n"),
		},
		{
			name:  "authored query over the consumed token ids",
			check: "ARCH612",
			path:  "db/queries/gateways/gateways.sql",
			mutate: appendTo("-- name: Spent :many\n" +
				"SELECT jti FROM pluto_machine_federated_jtis;\n"),
		},
		{
			name:  "authored code imports the federated runtime",
			check: "ARCH610",
			path:  "internal/logic/gateways/federate.go",
			mutate: func(string) string {
				return "package gateways\n\nimport \"" + module +
					"internal/storage/machineauth\"\n\n" +
					"var _ = machineauth.NewFederatedEnroller\n"
			},
		},
	})
}
