package project

import (
	"path/filepath"
	"strings"
	"testing"
)

// deliveryFixture adds one declared delivery with a typed message and two
// transport settings to the generatable authored fixture.
func deliveryFixture(t *testing.T) Manifest {
	t.Helper()

	m := generatableSeamFixture(t)
	m.Models = append(m.Models, Model{
		ID: "audit.Welcome",
		Fields: []string{
			"recipient:string", "name:string", "sent_at:time",
			"extra:json",
		},
	})
	m.Deliveries = []Delivery{{
		Name:        "welcome",
		Message:     "audit.Welcome",
		MaxAttempts: 4,
		Settings:    []string{"smtp_addr", "from"},
	}}

	return m
}

func TestDeliveryManifestValidatesAndRoundTrips(t *testing.T) {
	m := deliveryFixture(t)
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}

	data, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(data), "[[deliveries]]") ||
		!strings.Contains(string(data), "max_attempts = 4") {
		t.Fatalf("encoded manifest lacks the delivery:\n%s", data)
	}

	decoded, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	if len(decoded.Deliveries) != 1 {
		t.Fatalf("round trip lost the delivery: %+v", decoded.Deliveries)
	}

	delivery := decoded.Deliveries[0]
	if delivery.Name != "welcome" || delivery.Message != "audit.Welcome" ||
		delivery.MaxAttempts != 4 || delivery.JobKind() != "delivery.welcome" ||
		delivery.SettingEnv("smtp_addr") != "DELIVERY_WELCOME_SMTP_ADDR" {
		t.Fatalf("round trip changed the delivery: %+v", delivery)
	}
}

func TestDeliveryManifestRejections(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*Manifest)
		want   string
	}{
		"missing budget": {
			func(m *Manifest) {
				m.Deliveries[0].MaxAttempts = 0
			},
			"max_attempts is required",
		},
		"negative budget": {
			func(m *Manifest) {
				m.Deliveries[0].MaxAttempts = -1
			},
			"max_attempts -1 is invalid",
		},
		"unbounded budget": {
			func(m *Manifest) {
				m.Deliveries[0].MaxAttempts = 101
			},
			"must be finite, 1 to 100",
		},
		"missing model": {
			func(m *Manifest) {
				m.Deliveries[0].Message = ""
			},
			"message is required",
		},
		"undeclared model": {
			func(m *Manifest) {
				m.Deliveries[0].Message = "audit.Ghost"
			},
			"is not a declared [[models]] entry",
		},
		"bad name": {
			func(m *Manifest) {
				m.Deliveries[0].Name = "Welcome-Mail"
			},
			"lowercase Go identifier",
		},
		"keyword name": {
			func(m *Manifest) {
				m.Deliveries[0].Name = "func"
			},
			"lowercase Go identifier",
		},
		"duplicate": {
			func(m *Manifest) {
				m.Deliveries = append(m.Deliveries, m.Deliveries[0])
			},
			"duplicate delivery welcome",
		},
		"bad setting": {
			func(m *Manifest) {
				m.Deliveries[0].Settings = []string{"Smtp"}
			},
			"must be snake_case",
		},
		"repeated setting": {
			func(m *Manifest) {
				m.Deliveries[0].Settings = []string{"from", "from"}
			},
			"repeats or collides",
		},
		"job kind collision": {
			func(m *Manifest) {
				m.Jobs = append(m.Jobs, Job{
					Group:     "audit",
					Action:    "Welcome",
					Operation: m.Operations[0].ID(),
					Kind:      "delivery.welcome",
				})
			},
			"collides with the job kind",
		},
		"no authored operation": {
			func(m *Manifest) {
				m.Operations = nil
				m.Endpoints = nil
				m.Jobs = nil
				m.Agents = nil
				m.Ports = nil
				m.Lookups = nil
				m.Principals = nil
			},
			"require at least one body = \"authored\"",
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := deliveryFixture(t)
			test.change(&m)

			err := m.Validate()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("want %q, got %v", test.want, err)
			}
		})
	}
}

func TestDeliveryRequiresTheCandidateProfile(t *testing.T) {
	m := deliveryFixture(t)
	m.Boundary = BoundaryProfile{}
	m.Operations = nil
	m.Endpoints = nil

	err := m.Validate()
	if err == nil || !strings.Contains(err.Error(), "candidate profile") {
		t.Fatalf("published project accepted a delivery: %v", err)
	}
}

func TestDeliveryManagedFiles(t *testing.T) {
	m := deliveryFixture(t)

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	message := string(files["internal/messages/welcome/message_gen.go"])
	for _, want := range []string{
		"type Message struct",
		"`json:\"recipient\"`",
		"time.Time",
		"`json:\"sent_at\"`",
		"json.RawMessage",
	} {
		if !strings.Contains(message, want) {
			t.Fatalf("message lacks %q:\n%s", want, message)
		}
	}

	contract := string(files["internal/senders/welcome/contract_gen.go"])
	for _, want := range []string{
		"type Settings struct",
		"SmtpAddr string",
		"type Attempt struct",
		") error = Send",
		"ErrPermanent",
	} {
		if !strings.Contains(contract, want) {
			t.Fatalf("contract lacks %q:\n%s", want, contract)
		}
	}

	handler := string(files["internal/delivery/welcome/handler_gen.go"])
	for _, want := range []string{
		`const Kind jobs.Kind = "delivery.welcome"`,
		"const MaxAttempts = 4",
		"Key:         delivery.ID",
		"definition.Bind(",
	} {
		if !strings.Contains(handler, want) {
			t.Fatalf("handler lacks %q:\n%s", want, handler)
		}
	}

	worker := string(files[candidateRuntimeFile])
	if !strings.Contains(worker, "bindCandidateDeliveries(handlers)") {
		t.Fatal("the worker does not bind the delivery handlers")
	}

	if _, ok := files["internal/senders/welcome/sender.go"]; ok {
		t.Fatal("the authored sender is managed")
	}
}

// Transport settings reach the sender only from generated wiring, which is
// the sole reader of the environment.
func TestDeliverySettingsComeFromGeneratedWiring(t *testing.T) {
	files, err := candidateManaged(deliveryFixture(t))
	if err != nil {
		t.Fatal(err)
	}

	wiring := string(files[deliveryWiringFile])
	for _, want := range []string{
		`os.Getenv(config.Prefix + key)`,
		`"DELIVERY_WELCOME_SMTP_ADDR"`,
		`"DELIVERY_WELCOME_FROM"`,
		"welcomesenders.Send(ctx, settings, attempt, message)",
	} {
		if !strings.Contains(wiring, want) {
			t.Fatalf("wiring lacks %q:\n%s", want, wiring)
		}
	}

	stubs, err := DeliverySenderStubs(deliveryFixture(t))
	if err != nil {
		t.Fatal(err)
	}

	for _, source := range []string{
		string(stubs[deliverySenderFile("welcome")]),
		string(files["internal/senders/welcome/contract_gen.go"]),
	} {
		for _, forbidden := range []string{`"os"`, "os.Getenv", `"syscall"`} {
			if strings.Contains(source, forbidden) {
				t.Fatalf("sender package reads the host: %q", forbidden)
			}
		}
	}
}

// The generated enqueue, handler and wiring never log, print or format the
// message: they have no logger and take no field of it.
func TestDeliveryGeneratedCodeNeverLogsThePayload(t *testing.T) {
	files, err := candidateManaged(deliveryFixture(t))
	if err != nil {
		t.Fatal(err)
	}

	scope := string(files[scopeFile])
	start := strings.Index(scope, "// ErrDeliveryMessage")
	end := strings.Index(scope, "// Bind is a capability")

	if start < 0 || end < start {
		t.Fatal("scope lacks the delivery enqueue")
	}

	text := func(path string) string {
		return string(files[path])
	}

	generated := map[string]string{
		"scope enqueue":   scope[start:end],
		"handler":         text(deliveryHandlerFile("welcome")),
		"wiring":          text(deliveryWiringFile),
		"message":         text(deliveryMessageFile("welcome")),
		"sender contract": text(deliveryContractFile("welcome")),
	}

	for name, source := range generated {
		for _, forbidden := range []string{
			"slog", "\"log\"", "log.", "fmt.Print", "fmt.Sprint",
			"%v", "%+v", "%#v", "Logger", "Debug(", "Info(", "Error(",
		} {
			if strings.Contains(source, forbidden) {
				t.Errorf("%s may log: found %q", name, forbidden)
			}
		}
	}
}

func TestDeliverySenderScaffoldIsCreateOnceAndFailsClosed(t *testing.T) {
	m := deliveryFixture(t)

	stubs, err := DeliverySenderStubs(m)
	if err != nil {
		t.Fatal(err)
	}

	if len(stubs) != 1 {
		t.Fatalf("stubs: %d", len(stubs))
	}

	source := string(stubs["internal/senders/welcome/sender.go"])
	if strings.Contains(source, "DO NOT EDIT") ||
		!strings.Contains(source, "func Send(") ||
		!strings.Contains(source, "requires a Send implementation") {
		t.Fatalf("scaffold:\n%s", source)
	}

	for _, claim := range []string{"exactly once", "exactly-once"} {
		if strings.Contains(source, claim) &&
			!strings.Contains(source, "never exactly once") {
			t.Fatalf("scaffold claims %q", claim)
		}
	}

	managed, err := CandidateManagedPaths(m)
	if err != nil {
		t.Fatal(err)
	}

	if managed["internal/senders/welcome/sender.go"] {
		t.Fatal("the authored sender is managed")
	}

	for _, path := range []string{
		"internal/messages/welcome/message_gen.go",
		"internal/senders/welcome/contract_gen.go",
		"internal/delivery/welcome/handler_gen.go",
		deliveryWiringFile,
	} {
		if !managed[path] {
			t.Fatalf("%s is not managed", path)
		}
	}
}

func TestDeliveryWiringBindsEveryHandler(t *testing.T) {
	m := deliveryFixture(t)

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	wiring := string(files[deliveryWiringFile])
	for _, want := range []string{
		"func bindCandidateDeliveries(",
		"func bindCandidateWelcomeDelivery(",
		"func candidateDeliverySetting(",
	} {
		if !strings.Contains(wiring, want) {
			t.Fatalf("wiring lacks %q", want)
		}
	}
}

const deliveryDeclarations = `
[[models]]
id="audit.Welcome"
fields=["recipient:string","name:string"]
[[deliveries]]
name="welcome"
message="audit.Welcome"
max_attempts=4
settings=["smtp_addr"]
`

func deliveryDiagnostics(
	t *testing.T,
	files map[string]string,
) []ArchitectureDiagnostic {
	t.Helper()

	root := candidateReviewFixture(t, files)
	diagnostics, _ := inspectCandidateBoundaries(
		root,
		candidateReviewModule,
		[]byte(
			candidateReviewMetadata(t)+authoredDeclarations+
				deliveryDeclarations,
		),
	)

	return diagnostics
}

func senderSource(imports ...string) string {
	var source strings.Builder

	source.WriteString("package welcome\n\nimport (\n")

	for index, path := range imports {
		source.WriteString("\t_" + strings.Repeat("x", index) + " ")
		source.WriteString("\"" + path + "\"\n")
	}

	source.WriteString(")\n\nfunc Send() {}\n")

	return source.String()
}

const senderFile = "internal/senders/welcome/sender.go"

// A sender that imports a network delivery client passes the checks.
func TestDeliverySenderAllowsDeliveryClients(t *testing.T) {
	diagnostics := deliveryDiagnostics(t, map[string]string{
		senderFile: senderSource(
			"context",
			"crypto/tls",
			"net",
			"net/http",
			"net/smtp",
			"encoding/json",
			"example.org/mail/provider",
			candidateReviewModule+"/internal/messages/welcome",
		),
	})

	for _, id := range []string{
		deliverySenderRule, "ARCH602", "ARCH608", "ARCH609", "ARCH610",
		"ARCH611",
	} {
		if candidateReviewHas(diagnostics, id, senderFile) {
			t.Fatalf("allowed sender rejected by %s: %+v", id, diagnostics)
		}
	}
}

func TestDeliverySenderRejectsEveryAuthorityImport(t *testing.T) {
	module := candidateReviewModule

	for _, path := range []string{
		module,
		module + "/internal/models/audit",
		module + "/internal/ports/audit",
		module + "/internal/logic/audit",
		module + "/internal/rules/audit",
		module + "/internal/adapters/audit",
		module + "/internal/scope",
		module + "/internal/storage/queries/audit",
		module + "/internal/storage/identity",
		module + "/internal/domain",
		module + "/internal/messages/other",
		module + "/internal/senders/other",
		"github.com/plutoframework/pluto-auth",
		"github.com/plutoframework/pluto-rbac",
		"github.com/plutoframework/pluto-rbac/identity",
		"github.com/plutoframework/pluto-jobs",
		"github.com/plutoframework/pluto-core/state",
		"github.com/jackc/pgx/v5",
		"github.com/jackc/pgx/v5/pgxpool",
		"github.com/redis/go-redis/v9",
		"github.com/lib/pq",
		"database/sql",
		"os",
		"os/exec",
		"syscall",
		"unsafe",
		"reflect",
		"plugin",
		"C",
	} {
		t.Run(path, func(t *testing.T) {
			diagnostics := deliveryDiagnostics(t, map[string]string{
				senderFile: senderSource("context", path),
			})

			if !candidateReviewHas(
				diagnostics, deliverySenderRule, senderFile,
			) {
				t.Fatalf("sender import accepted: %+v", diagnostics)
			}
		})
	}
}

func TestDeliverySenderMustDeclareSend(t *testing.T) {
	diagnostics := deliveryDiagnostics(t, map[string]string{
		senderFile: "package welcome\n\nfunc helper() {}\n",
	})

	if !candidateReviewHas(diagnostics, "ARCH611", senderFile) {
		t.Fatalf("a sender without Send was accepted: %+v", diagnostics)
	}

	missing := deliveryDiagnostics(t, nil)
	if !candidateReviewHas(missing, "ARCH611", senderFile) {
		t.Fatalf("a missing sender was accepted: %+v", missing)
	}
}

// Only declared deliveries own a sender directory, and the generated message
// package takes no authored file.
func TestDeliverySenderOwnershipIsExact(t *testing.T) {
	for _, path := range []string{
		"internal/senders/ghost/sender.go",
		"internal/messages/welcome/extra.go",
		"internal/delivery/welcome/extra.go",
	} {
		t.Run(path, func(t *testing.T) {
			diagnostics := deliveryDiagnostics(t, map[string]string{
				path:       "package welcome\n\nfunc Extra() {}\n",
				senderFile: senderSource(),
			})

			if !candidateReviewHas(diagnostics, "ARCH602", path) {
				t.Fatalf("unowned source accepted: %+v", diagnostics)
			}
		})
	}
}

// ARCH610 keeps authored rules, logic and adapters off the network and the
// host, with or without deliveries; logic and adapters may build a message.
func TestDeliveryDoesNotLoosenAuthoredRoles(t *testing.T) {
	message := candidateReviewModule + "/internal/messages/welcome"

	for name, test := range map[string]struct {
		path, source string
		rejected     bool
	}{
		"logic net": {
			"internal/logic/audit/x.go",
			"package audit\n\nimport _ \"net\"\n", true,
		},
		"logic net/smtp": {
			"internal/logic/audit/x.go",
			"package audit\n\nimport _ \"net/smtp\"\n", true,
		},
		"logic os": {
			"internal/logic/audit/x.go",
			"package audit\n\nimport _ \"os\"\n", true,
		},
		"adapter net/http": {
			"internal/adapters/audit/x.go",
			"package audit\n\nimport _ \"net/http\"\n", true,
		},
		"adapter os": {
			"internal/adapters/audit/x.go",
			"package audit\n\nimport _ \"os\"\n", true,
		},
		"rules net": {
			"internal/rules/audit/x.go",
			"package audit\n\nimport _ \"net\"\n", true,
		},
		"rules os": {
			"internal/rules/audit/x.go",
			"package audit\n\nimport _ \"os\"\n", true,
		},
		"logic imports the sender": {
			"internal/logic/audit/x.go",
			"package audit\n\nimport _ \"" + candidateReviewModule +
				"/internal/senders/welcome\"\n", true,
		},
		"logic imports the handler": {
			"internal/logic/audit/x.go",
			"package audit\n\nimport _ \"" + candidateReviewModule +
				"/internal/delivery/welcome\"\n", true,
		},
		"rules import the message": {
			"internal/rules/audit/x.go",
			"package audit\n\nimport _ \"" + message + "\"\n", true,
		},
		"logic builds the message": {
			"internal/logic/audit/x.go",
			"package audit\n\nimport _ \"" + message + "\"\n", false,
		},
		"adapter builds the message": {
			"internal/adapters/audit/x.go",
			"package audit\n\nimport _ \"" + message + "\"\n", false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			diagnostics := deliveryDiagnostics(t, map[string]string{
				test.path:  test.source,
				senderFile: senderSource(),
			})

			if got := candidateReviewHas(
				diagnostics, "ARCH610", test.path,
			); got != test.rejected {
				t.Fatalf("ARCH610 = %v, want %v: %+v", got, test.rejected,
					diagnostics)
			}
		})
	}
}

// The generated delivery files pass the canonical architecture inspection of
// a whole application tree, with a sender that imports net/smtp.
func TestDeliveryGeneratedTreePassesVet(t *testing.T) {
	m := deliveryFixture(t)

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	stubs, err := DeliverySenderStubs(m)
	if err != nil {
		t.Fatal(err)
	}

	for path, source := range stubs {
		files[path] = source
	}

	files[deliverySenderFile("welcome")] = []byte(`package welcome

import (
	"context"
	"net/smtp"

	messages "` + m.Project.Module + `/internal/messages/welcome"
)

func Send(
	ctx context.Context,
	settings Settings,
	attempt Attempt,
	message messages.Message,
) error {
	_, _ = ctx, attempt

	return smtp.SendMail(
		settings.SmtpAddr,
		nil,
		settings.From,
		[]string{message.Recipient},
		[]byte(message.Name),
	)
}
`)

	metadata, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}

	files["pluto.toml"] = metadata
	files["go.mod"] = []byte("module " + m.Project.Module + "\n")

	root := t.TempDir()
	writeRendered(t, root, files)

	report := InspectArchitecture(root)

	for _, diagnostic := range report.Diagnostics {

		for _, prefix := range []string{
			"internal/messages/", "internal/senders/", "internal/delivery/",
			deliveryWiringFile,
		} {
			if strings.HasPrefix(diagnostic.File, prefix) {
				t.Errorf("delivery file refused: %+v", diagnostic)
			}
		}
	}

	// The same tree with a sender that reads the host fails the inspection
	// that pluto vet runs.
	writeRendered(t, root, map[string][]byte{
		deliverySenderFile("welcome"): []byte(
			"package welcome\n\nimport _ \"os\"\n\nfunc Send() {}\n",
		),
	})

	refused := false

	for _, diagnostic := range InspectArchitecture(root).Diagnostics {
		if diagnostic.ID == deliverySenderRule &&
			diagnostic.File == deliverySenderFile("welcome") {
			refused = true
		}
	}

	if !refused {
		t.Error("pluto vet accepted a sender that imports os")
	}

	roles := map[string]string{}
	for _, item := range report.Packages {
		roles[item.Path] = item.Role
	}

	for path, role := range map[string]string{
		"internal/messages/welcome": "contract",
		"internal/senders/welcome":  "infrastructure",
		"internal/delivery/welcome": "entry",
	} {
		if roles[path] != role {
			t.Errorf("role of %s = %q, want %q", path, roles[path], role)
		}
	}
}

// An authored copy of a delivery handler is refused outside the managed
// files, and a hand edit of a managed delivery file is named.
func TestDeliveryManagedFilesAreIntegrityChecked(t *testing.T) {
	m := deliveryFixture(t)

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

	for _, path := range []string{
		"internal/delivery/welcome/handler_gen.go",
		"internal/senders/welcome/contract_gen.go",
		"internal/messages/welcome/message_gen.go",
		deliveryWiringFile,
	} {
		full := filepath.Join(root, path)

		original := files[path]
		edited := append(
			append([]byte{}, original...),
			"\nfunc handEdited() {}\n"...,
		)

		writeRendered(t, root, map[string][]byte{path: edited})

		err := Contracts(root, m)
		if err == nil || !strings.Contains(err.Error(), path) ||
			!strings.Contains(err.Error(), "generated contract differs") {
			t.Errorf("hand edit of %s: %v", full, err)
		}

		writeRendered(t, root, map[string][]byte{path: original})
	}
}
