package project

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// deliveryModules pins the unreleased candidate libraries the generated
// delivery packages compile against. They resolve from the local module
// cache only; a host without them skips the compiled tests.
const deliveryModules = `module example.test/delivapp

go 1.25.5

require (
	github.com/jackc/pgx/v5 v5.11.0
	github.com/plutoframework/pluto-auth v0.4.1-0.20261130201650-25e4329cdfda
	github.com/plutoframework/pluto-core v0.4.1-0.20261114235903-2a029e2d91ca
	github.com/plutoframework/pluto-jobs v0.1.2-0.20261102064703-75661f11d328
	github.com/plutoframework/pluto-jobs/stores/postgres ` +
	`v0.1.1-0.20261102064703-75661f11d328
	github.com/plutoframework/pluto-rbac v0.1.1-0.20261115005105-3163da3e1d22
	github.com/plutoframework/pluto-rbac/identity ` +
	`v0.0.0-20261115005105-3163da3e1d22
)
`

// offlineGo runs go in dir without network access or checksum lookups.
func offlineGo(
	t *testing.T,
	dir string,
	arguments ...string,
) (string, error) {
	t.Helper()

	command := exec.Command("go", arguments...)
	command.Dir = dir

	command.Env = append(
		os.Environ(),
		"GOFLAGS=-mod=mod",
		"GOPROXY=off",
		"GOSUMDB=off",
		"GONOSUMDB=*",
		"GOWORK=off",
	)

	var output bytes.Buffer

	command.Stdout = &output
	command.Stderr = &output

	err := command.Run()

	return output.String(), err
}

// deliveryAppModules are the extra libraries the generated app package needs
// beyond the delivery packages.
const deliveryAppModules = `
require (
	github.com/go-chi/chi/v5 v5.5.0
	github.com/plutoframework/pluto-auth/methods/password ` +
	`v0.4.1-0.20261130201650-25e4329cdfda
	github.com/plutoframework/pluto-auth/stores/postgres ` +
	`v0.5.1-0.20261130201650-25e4329cdfda
	github.com/plutoframework/pluto-core/stores/postgres ` +
	`v0.1.1-0.20261114235903-2a029e2d91ca
)
`

// deliveryRecordingSender replaces the scaffold in the compiled app test: it
// records what the generated worker hands it.
const deliveryRecordingSender = `package welcome

import (
	"context"
	"sync"

	messages "example.test/delivapp/internal/messages/welcome"
)

type Call struct {
	Settings Settings
	Attempt  Attempt
	Message  messages.Message
}

var (
	mutex    sync.Mutex
	recorded []Call
)

func Reset() {
	mutex.Lock()
	defer mutex.Unlock()

	recorded = nil
}

func Calls() []Call {
	mutex.Lock()
	defer mutex.Unlock()

	return append([]Call(nil), recorded...)
}

func Send(
	_ context.Context,
	settings Settings,
	attempt Attempt,
	message messages.Message,
) error {
	mutex.Lock()
	defer mutex.Unlock()

	recorded = append(recorded, Call{settings, attempt, message})

	return nil
}
`

// deliveryApplication writes the generated delivery packages and the scope
// package into a module of their own, with the scaffolded sender.
func deliveryApplication(t *testing.T) string {
	t.Helper()

	m := deliveryFixture(t)
	m.Project.Module = "example.test/delivapp"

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

	for name, target := range map[string]string{
		"handler_test.go.txt": "internal/delivery/welcome/handler_test.go",
		"notify_test.go.txt":  "internal/scope/notify_test.go",
	} {
		source, err := os.ReadFile(filepath.Join("testdata", "delivery", name))
		if err != nil {
			t.Fatal(err)
		}

		files[target] = source
	}

	files["go.mod"] = []byte(deliveryModules)

	root := t.TempDir()
	writeRendered(t, root, files)

	packages := []string{
		"./internal/scope/",
		"./internal/messages/...",
		"./internal/senders/...",
		"./internal/delivery/...",
	}

	if output, err := offlineGo(
		t, root, append([]string{"list", "-deps"}, packages...)...,
	); err != nil {
		t.Skipf(
			"candidate modules are not in the local module cache: %s",
			strings.TrimSpace(output),
		)
	}

	return root
}

// The generated scope, message, sender contract and worker handler compile
// against the candidate libraries and pass their behavior tests: a failed
// send is retried to max_attempts with one idempotency key, and a rolled-back
// transaction leaves no delivery job.
func TestDeliveryGeneratedPackagesCompileAndBehave(t *testing.T) {
	root := deliveryApplication(t)

	output, err := offlineGo(
		t, root,
		"test", "-race", "-count=1", "-v",
		"./internal/scope/", "./internal/delivery/...",
	)
	if err != nil {
		t.Fatalf("generated delivery packages fail:\n%s", output)
	}

	for _, name := range []string{
		"TestFailedSendRetriesToBudgetWithOneKey",
		"TestRecoveredSendStopsRetrying",
		"TestPermanentFailureIsNotRetried",
		"TestForgedDeliveriesNeverReachTheSender",
		"TestNotifyJoinsTheBusinessTransaction",
		"TestNotifyRequiresAVerifiedTransaction",
		"TestNotifyOnlyQueuesDeclaredDeliveries",
		"TestNotifyErrorsNeverCarryTheMessage",
	} {
		if !strings.Contains(output, "--- PASS: "+name) {
			t.Errorf("%s did not run and pass:\n%s", name, output)
		}
	}
}

// A sender that imports net/smtp compiles as part of the generated worker's
// packages: the contract asserts its exact shape.
func TestDeliveryNetworkSenderCompilesAgainstTheContract(t *testing.T) {
	root := deliveryApplication(t)

	sender := `package welcome

import (
	"context"
	"net/smtp"

	messages "example.test/delivapp/internal/messages/welcome"
)

func Send(
	ctx context.Context,
	settings Settings,
	attempt Attempt,
	message messages.Message,
) error {
	_ = ctx

	return smtp.SendMail(
		settings.SmtpAddr,
		nil,
		settings.From,
		[]string{message.Recipient},
		[]byte(attempt.Key),
	)
}
`
	writeRendered(t, root, map[string][]byte{
		"internal/senders/welcome/sender.go": []byte(sender),
	})

	if output, err := offlineGo(
		t, root, "build", "./internal/senders/...", "./internal/delivery/...",
	); err != nil {
		t.Fatalf("network sender does not build:\n%s", output)
	}

	// A sender of the wrong shape cannot be wired.
	writeRendered(t, root, map[string][]byte{
		"internal/senders/welcome/sender.go": []byte(
			"package welcome\n\nfunc Send() error { return nil }\n",
		),
	})

	if _, err := offlineGo(
		t, root, "build", "./internal/senders/...",
	); err == nil {
		t.Fatal("a sender of the wrong shape was accepted")
	}
}

// deliveryWorkerApplication also writes the generated app package, whose
// worker factory binds every delivery handler. The fixture's adapter and
// query packages are the scaffolds and stubs of an application whose sqlc
// output is not generated here.
func deliveryWorkerApplication(t *testing.T) string {
	t.Helper()

	m := deliveryFixture(t)
	m.Project.Module = "example.test/delivapp"

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	adapters, err := AuthoredAdapterStubs(m)
	if err != nil {
		t.Fatal(err)
	}

	for path, source := range adapters {
		files[path] = source
	}

	for _, operation := range m.Operations {
		scaffold, err := candidateAuthoredScaffold(m, operation)
		if err != nil {
			t.Fatal(err)
		}

		for path, source := range scaffold {
			files[path] = source
		}
	}

	wiring, err := os.ReadFile(
		filepath.Join("testdata", "delivery", "wiring_test.go.txt"),
	)
	if err != nil {
		t.Fatal(err)
	}

	files["internal/app/delivery_wiring_test.go"] = wiring
	files["internal/senders/welcome/sender.go"] = []byte(
		deliveryRecordingSender,
	)
	files["internal/storage/queries/audit/stub.go"] = []byte(
		"package audit\n\ntype DBTX interface{}\n\ntype Queries struct{}\n\n" +
			"func New(DBTX) *Queries { return &Queries{} }\n",
	)
	files["internal/models/audit/event_stub.go"] = []byte(
		"package audit\n\ntype Event struct{}\n",
	)
	files["go.mod"] = []byte(deliveryModules + deliveryAppModules)

	root := t.TempDir()
	writeRendered(t, root, files)

	if output, err := offlineGo(
		t, root, "list", "-deps", "./internal/app/",
	); err != nil {
		t.Skipf(
			"candidate modules are not in the local module cache: %s",
			strings.TrimSpace(output),
		)
	}

	return root
}

// The generated worker registers every delivery handler, reads the transport
// settings from the environment through generated wiring and calls the
// authored sender with the decoded typed message.
func TestDeliveryWorkerCallsTheAuthoredSender(t *testing.T) {
	root := deliveryWorkerApplication(t)

	output, err := offlineGo(
		t, root,
		"test", "-count=1", "-v", "-run", "^TestWorker", "./internal/app/",
	)
	if err != nil {
		t.Fatalf("generated worker wiring fails:\n%s", output)
	}

	for _, name := range []string{
		"TestWorkerCallsTheSenderWithTheDecodedMessage",
		"TestWorkerRefusesMissingTransportSettings",
	} {
		if !strings.Contains(output, "--- PASS: "+name) {
			t.Errorf("%s did not run and pass:\n%s", name, output)
		}
	}
}
