package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// deliverySecretFixture declares one delivery whose message carries a
// one-time code and a token that must be sealed at rest.
func deliverySecretFixture(t *testing.T) Manifest {
	t.Helper()

	m := generatableSeamFixture(t)
	m.Models = append(m.Models, Model{
		ID: "audit.Reset",
		Fields: []string{
			"recipient:string", "code:string", "token:hex", "ttl:int64",
		},
	})
	m.Deliveries = []Delivery{{
		Name:        "reset",
		Message:     "audit.Reset",
		MaxAttempts: 3,
		Settings:    []string{"from"},
		Secrets:     []string{"code", "token"},
	}}

	return m
}

func TestDeliverySecretsValidateAndRoundTrip(t *testing.T) {
	m := deliverySecretFixture(t)
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}

	data, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(data), "secrets = ['code', 'token']") {
		t.Fatalf("secrets are not in pluto.toml:\n%s", data)
	}

	parsed, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	delivery := parsed.Deliveries[0]
	if len(delivery.Secrets) != 2 || delivery.Secrets[1] != "token" ||
		delivery.SealEnv() != "DELIVERY_RESET_SEAL_KEY" {
		t.Fatalf("round trip changed the delivery: %+v", delivery)
	}
}

func TestDeliverySecretRejections(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*Manifest)
		want   string
	}{
		"unknown field": {
			func(m *Manifest) {
				m.Deliveries[0].Secrets = []string{"password"}
			},
			`secret "password" is not a field of message model audit.Reset`,
		},
		"empty name": {
			func(m *Manifest) {
				m.Deliveries[0].Secrets = []string{""}
			},
			`secret "" is not a field`,
		},
		"integer field": {
			func(m *Manifest) {
				m.Deliveries[0].Secrets = []string{"ttl"}
			},
			`secret "ttl" has type int64: only string and hex`,
		},
		"duplicate": {
			func(m *Manifest) {
				m.Deliveries[0].Secrets = []string{"code", "code"}
			},
			`secret "code" is repeated`,
		},
		"reserved setting": {
			func(m *Manifest) {
				m.Deliveries[0].Settings = []string{"seal_key"}
			},
			`setting "seal_key" is reserved`,
		},
		"too many": {
			func(m *Manifest) {
				m.Deliveries[0].Secrets = make([]string, 17)
			},
			"at most 16 secrets",
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := deliverySecretFixture(t)
			test.change(&m)

			err := m.Validate()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("want %q, got %v", test.want, err)
			}
		})
	}
}

// Only a delivery with secrets gets the sealing package, key wiring and the
// sealing handler; the rest of the seam is unchanged.
func TestDeliverySealingIsGeneratedOnlyForSecrets(t *testing.T) {
	plain, err := candidateManaged(deliveryFixture(t))
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := plain[deliverySealFile]; ok {
		t.Fatal("a delivery without secrets generated the sealing package")
	}

	for _, source := range []string{
		string(plain[scopeDeliveryFile]),
		string(plain[deliveryHandlerFile("welcome")]),
		string(plain[deliveryWiringFile]),
	} {
		if strings.Contains(source, "deliveryseal") {
			t.Fatal("a delivery without secrets references the sealing key")
		}
	}

	files, err := candidateManaged(deliverySecretFixture(t))
	if err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string][]string{
		deliverySealFile: {"aes.NewCipher", "func Seal(", "func Open("},
		scopeDeliveryFile: {
			"deliveryseal.Seal(", `"DELIVERY_RESET_SEAL_KEY"`,
			"ErrDeliverySeal",
		},
		deliveryHandlerFile("reset"): {
			"deliveryseal.Open(", "key deliveryseal.Key", "ErrOpen",
		},
		deliveryWiringFile: {
			"candidateDeliveryKey(", `"DELIVERY_RESET_SEAL_KEY"`,
		},
	} {
		source := string(files[path])
		for _, text := range want {
			if !strings.Contains(source, text) {
				t.Errorf("%s lacks %q", path, text)
			}
		}
	}
}

// Generated enqueue, handler, wiring and sealing code has no logger and never
// formats a value, sealed or plain.
func TestDeliverySecretCodeNeverLogsAValue(t *testing.T) {
	files, err := candidateManaged(deliverySecretFixture(t))
	if err != nil {
		t.Fatal(err)
	}

	scope := string(files[scopeDeliveryFile])
	start := strings.Index(scope, "// ErrDeliveryMessage")

	if start < 0 {
		t.Fatal("scope lacks the delivery enqueue")
	}

	generated := map[string]string{
		"scope enqueue": scope[start:],
		"handler":       string(files[deliveryHandlerFile("reset")]),
		"wiring":        string(files[deliveryWiringFile]),
		"message":       string(files[deliveryMessageFile("reset")]),
		"sealing":       string(files[deliverySealFile]),
	}

	for name, source := range generated {
		for _, forbidden := range []string{
			"slog", "\"log\"", "log.", "fmt.Print", "fmt.Sprint",
			"fmt.Errorf", "%v", "%+v", "%#v", "Logger", "Debug(", "Info(",
			"Error(", "Warn(",
		} {
			if strings.Contains(source, forbidden) {
				t.Errorf("%s may log: found %q", name, forbidden)
			}
		}
	}
}

// The sender role stays capability-less when a delivery has secrets: it
// cannot reach the sealing package, the key configuration, os or storage.
func TestDeliverySenderCannotReachTheSealingKey(t *testing.T) {
	module := candidateReviewModule

	for _, path := range []string{
		module + "/internal/deliveryseal",
		module + "/internal/config",
		module + "/internal/scope",
		module + "/internal/storage/queries/audit",
		"os",
		"syscall",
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

// secretApplication writes the generated delivery packages of the secret
// fixture, the sealing package and the behavior tests into a module of their
// own, or skips when the candidate libraries are not in the module cache.
func secretApplication(t *testing.T, worker bool) string {
	t.Helper()

	m := deliverySecretFixture(t)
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

	targets := map[string]string{
		"handler_test.go.txt": "internal/delivery/reset/handler_test.go",
		"notify_test.go.txt":  "internal/scope/notify_test.go",
		"seal_test.go.txt":    "internal/deliveryseal/seal_test.go",
	}

	if worker {
		targets = map[string]string{
			"wiring_test.go.txt": "internal/app/delivery_wiring_test.go",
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

		files["internal/senders/reset/sender.go"] = []byte(
			strings.ReplaceAll(deliveryRecordingSender, "welcome", "reset"),
		)
		files["internal/storage/queries/audit/stub.go"] = []byte(
			"package audit\n\ntype DBTX interface{}\n\ntype Queries " +
				"struct{}\n\nfunc New(DBTX) *Queries { return &Queries{} }\n",
		)
		files["internal/models/audit/event_stub.go"] = []byte(
			"package audit\n\ntype Event struct{}\n",
		)
	}

	for name, target := range targets {
		source, err := os.ReadFile(
			filepath.Join("testdata", "delivery", "secret", name),
		)
		if err != nil {
			t.Fatal(err)
		}

		files[target] = source
	}

	files["go.mod"] = []byte(deliveryModules)
	if worker {
		files["go.mod"] = []byte(deliveryModules + deliveryAppModules)
	}

	root := t.TempDir()
	writeRendered(t, root, files)

	packages := []string{
		"./internal/scope/",
		"./internal/deliveryseal/",
		"./internal/delivery/...",
	}
	if worker {
		packages = []string{"./internal/app/"}
	}

	if output, err := offlineGo(
		t, root, append([]string{"list", "-deps"}, packages...)...,
	); err != nil {
		const reason = "candidate modules are not in the local module cache: %s"

		// The candidate profile must prove these tests ran, so a missing
		// module is a failure there instead of a skip.
		if os.Getenv("PLUTO_CLI_CANDIDATE_PROFILE") == "1" {
			t.Fatalf(reason, strings.TrimSpace(output))
		}

		t.Skipf(reason, strings.TrimSpace(output))
	}

	return root
}

// The generated enqueue stores secret fields sealed, never in plaintext, the
// handler opens them for the sender, and the sealing package binds a value to
// its delivery and field.
func TestDeliverySecretsAreSealedAtRest(t *testing.T) {
	root := secretApplication(t, false)

	output, err := offlineGo(
		t, root,
		"test", "-race", "-count=1", "-v",
		"./internal/scope/", "./internal/deliveryseal/",
		"./internal/delivery/...",
	)
	if err != nil {
		t.Fatalf("generated sealing fails:\n%s", output)
	}

	for _, name := range []string{
		"TestNotifySealsSecretFieldsAtRest",
		"TestNotifyFailsClosedWithoutAKey",
		"TestHandlerOpensSecretsForTheSender",
		"TestHandlerRefusesValuesThatDoNotOpen",
		"TestSealRoundTripsAndBindsKindAndField",
		"TestParseKeyRejectsAnythingButAThirtyTwoByteKey",
		"TestKeyNeverFormatsItself",
	} {
		if !strings.Contains(output, "--- PASS: "+name) {
			t.Errorf("%s did not run and pass:\n%s", name, output)
		}
	}
}

// The generated worker reads the key from the environment and the authored
// sender receives the decrypted typed message.
func TestDeliveryWorkerPassesTheDecryptedMessage(t *testing.T) {
	root := secretApplication(t, true)

	output, err := offlineGo(
		t, root,
		"test", "-count=1", "-v", "-run", "^TestWorker", "./internal/app/",
	)
	if err != nil {
		t.Fatalf("generated worker wiring fails:\n%s", output)
	}

	for _, name := range []string{
		"TestWorkerPassesTheDecryptedMessageToTheSender",
		"TestWorkerRefusesAMissingSealingKey",
	} {
		if !strings.Contains(output, "--- PASS: "+name) {
			t.Errorf("%s did not run and pass:\n%s", name, output)
		}
	}
}
