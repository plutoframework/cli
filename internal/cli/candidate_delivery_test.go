package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/plutoframework/cli/internal/project"
)

const deliveryBlueprint = `[[roles]]
id = "member"
name = "Member"
description = "Adds notes."
permissions = ["notes.write"]

[[tables]]
group = "notes"
name = "notes"
tenant_column = "org_id"
row_security = true

[[queries]]
group = "notes"
files = ["db/queries/notes/*.sql"]
tables = ["notes"]

[[ports]]
id = "notes.Store"
adapter = "notes.NoteStore"
methods = ["Add(scope.Execution, models.NewNote) error"]

[[models]]
id = "notes.NewNote"
fields = ["email:string"]

[[models]]
id = "notes.Welcome"
fields = ["recipient:string", "code:string"]

[[operations]]
group = "notes"
action = "Add"
permission = "notes.write"
write = true
idempotency = "exempt"
replay_reason = "A repeated add only appends another note."
body = "authored"
resource = "notes.store"
resource_policy = "tenant"
ports = ["notes.Store"]
input = "notes.NewNote"

[[deliveries]]
name = "welcome"
message = "notes.Welcome"
max_attempts = 3
settings = ["smtp_addr"]
secrets = ["code"]

[authored]
`

// candidateSourceDirectories lays out the four candidate libraries as empty
// modules, which is all `pluto init` verifies before it records them.
func candidateSourceDirectories(t *testing.T) map[string]string {
	t.Helper()

	base := t.TempDir()
	sources := map[string]string{}

	for name, relatives := range map[string][]string{
		"auth": {"", "stores/postgres", "methods/password"},
		"rbac": {"", "identity"},
		"core": {"", "stores/postgres"},
		"jobs": {"", "stores/postgres"},
	} {
		library := "pluto-" + name
		sources[name] = filepath.Join(base, library)

		for _, relative := range relatives {
			directory := filepath.Join(sources[name], relative)
			if err := os.MkdirAll(directory, 0o755); err != nil {
				t.Fatal(err)
			}

			module := "module github.com/plutoframework/" +
				filepath.ToSlash(filepath.Join(library, relative)) +
				"\n\ngo 1.25.5\n"
			if err := os.WriteFile(
				filepath.Join(directory, "go.mod"),
				[]byte(module),
				0o644,
			); err != nil {
				t.Fatal(err)
			}
		}
	}

	return sources
}

// A blueprint with a declared delivery creates the managed delivery packages
// and the authored sender once; canonical checks then confine the sender.
func TestCandidateBlueprintCreatesTheDeliverySeam(t *testing.T) {
	root := temporary(t)
	sources := candidateSourceDirectories(t)

	args := []string{
		"--no-input", "init", ".",
		"--name", "dapp",
		"--module", "example.test/deliveries",
		"--env-prefix", "DAPP_",
		"--multi-tenant", "--local-credentials",
		"--no-mise", "--no-fnox", "--no-docker",
		"--boundary-profile", "candidate",
	}

	for name, source := range sources {
		args = append(args, "--candidate-"+name+"-source", source)
	}

	// The empty library modules cannot build the OpenAPI program, so init
	// reports that step failing after it has written every project file.
	if output, err := invoke(t, root, args...); err != nil &&
		!strings.Contains(err.Error(), "OpenAPI generation failed") {
		t.Fatalf("pluto %v: %v\n%s", args, err, output)
	}

	for path, body := range map[string]string{
		"db/migrations/010_notes.sql": "CREATE TABLE notes (\n" +
			"    org_id text NOT NULL,\n" +
			"    id bigserial PRIMARY KEY,\n" +
			"    email text NOT NULL\n);\n",
		"db/queries/notes/notes.sql": "-- name: AddNote :exec\n" +
			"INSERT INTO notes (org_id, email) " +
			"VALUES (@org_id, @email);\n",
	} {
		target := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(target, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	blueprint := filepath.Join(root, "deliveries-blueprint.toml")
	if err := os.WriteFile(
		blueprint, []byte(deliveryBlueprint), 0o644,
	); err != nil {
		t.Fatal(err)
	}

	dry := mustInvoke(
		t, root, "--no-input", "add", "blueprint", "--file", blueprint,
		"--dry-run",
	)

	created := []string{
		"internal/messages/welcome/message_gen.go",
		"internal/senders/welcome/contract_gen.go",
		"internal/senders/welcome/sender.go",
		"internal/delivery/welcome/handler_gen.go",
		"internal/app/candidate_delivery_gen.go",
		"internal/deliveryseal/seal_gen.go",
	}

	for _, path := range created {
		if !strings.Contains(dry, path) {
			t.Fatalf("dry run does not plan %s:\n%s", path, dry)
		}

		if _, err := os.Stat(filepath.Join(root, path)); err == nil {
			t.Fatalf("dry run wrote %s", path)
		}
	}

	mustInvoke(
		t, root, "--no-input", "add", "blueprint", "--file", blueprint,
	)

	for _, path := range created {
		if _, err := os.Stat(filepath.Join(root, path)); err != nil {
			t.Fatalf("blueprint did not create %s: %v", path, err)
		}
	}

	// The sealing package and the sealing enqueue and handler are managed
	// files: canonical inspection reports nothing against them.
	managed := map[string]bool{"internal/scope/delivery_gen.go": true}
	for _, path := range created {
		managed[path] = true
	}

	for _, diagnostic := range project.InspectArchitecture(root).Diagnostics {
		if managed[diagnostic.File] &&
			diagnostic.File != "internal/senders/welcome/sender.go" {
			t.Fatalf("managed delivery file refused: %+v", diagnostic)
		}
	}

	sender := filepath.Join(root, "internal/senders/welcome/sender.go")

	scaffold, err := os.ReadFile(sender)
	if err != nil || strings.Contains(string(scaffold), "DO NOT EDIT") ||
		!strings.Contains(string(scaffold), "func Send(") {
		t.Fatalf("sender scaffold: %v\n%s", err, scaffold)
	}

	senderDiagnostics := func() []string {
		ids := []string{}

		report := project.InspectArchitecture(root)

		for _, diagnostic := range report.Diagnostics {
			if diagnostic.File == "internal/senders/welcome/sender.go" {
				ids = append(ids, diagnostic.ID)
			}
		}

		return ids
	}

	if ids := senderDiagnostics(); len(ids) != 0 {
		t.Fatalf("the scaffolded sender is refused: %v", ids)
	}

	// A sender that imports a network client passes; one that reads the
	// environment or the application does not.
	for source, wantRefused := range map[string]bool{
		"import _ \"net/smtp\"\n": false,
		"import _ \"os\"\n":       true,
		"import _ \"example.test/deliveries/internal/scope\"\n": true,
	} {
		body := "package welcome\n\n" + source + "\nfunc Send() {}\n"
		if err := os.WriteFile(sender, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}

		refused := false

		for _, id := range senderDiagnostics() {
			refused = refused || id == "ARCH614"
		}

		if refused != wantRefused {
			t.Fatalf("%q refused = %v, want %v", source, refused, wantRefused)
		}
	}
}
