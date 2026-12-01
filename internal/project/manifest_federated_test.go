package project

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// federatedFixture is the machine fixture whose principal also accepts
// federated enrollment.
func federatedFixture(t *testing.T) Manifest {
	t.Helper()

	m := machineFixture(t)
	m.Roles[0].Permissions = append(
		m.Roles[0].Permissions,
		"gateways.manage",
	)
	m.Models = append(
		m.Models,
		Model{ID: "gateways.NewTrust", Fields: trustShapes[TrustCreate].input},
		Model{ID: "gateways.Trust", Fields: trustShapes[TrustCreate].output},
		Model{ID: "gateways.TrustSet", Fields: trustShapes[TrustList].output},
		Model{ID: "gateways.TrustRef", Fields: trustShapes[TrustDelete].input},
		Model{ID: "gateways.Deleted", Fields: trustShapes[TrustDelete].output},
	)
	m.Principals[0].Federated = &Federated{
		Audience:        "https://gateways.example.test",
		Issuers:         []string{"https://token.example.test"},
		Roles:           []string{m.Roles[0].ID},
		RoleColumn:      "role",
		AdminPermission: "gateways.manage",
		AdminResource:   "gateways.trust",
	}

	// The trust operations go first so the tail of the operation list stays
	// the enroll and heartbeat operations other tests index from the end.
	m.Operations = append(trustOperations(&m), m.Operations...)

	return m
}

// trustOperations are the three generated trust administration operations of
// the federated principal; a caller mutates one to break a rule at a time.
func trustOperations(m *Manifest) []Operation {
	base := Operation{
		Principal:      m.Principals[0].ID,
		Group:          "gateways",
		Permission:     m.Principals[0].Federated.AdminPermission,
		Body:           BodyAuthored,
		Resource:       m.Principals[0].Federated.AdminResource,
		ResourcePolicy: "tenant",
		Response:       ResponseObject,
	}

	create, list, remove := base, base, base

	create.Action, create.Trust = "TrustCreate", TrustCreate
	create.Write, create.Idempotency = true, "exempt"
	create.ReplayReason = "Each call mints a new trust entry."
	create.Input, create.Output = "gateways.NewTrust", "gateways.Trust"

	list.Action, list.Trust = "TrustList", TrustList
	list.Idempotency, list.Output = "none", "gateways.TrustSet"

	remove.Action, remove.Trust = "TrustDelete", TrustDelete
	remove.Write, remove.Idempotency = true, "exempt"
	remove.ReplayReason = "Deleting twice reports not found."
	remove.Input, remove.Output = "gateways.TrustRef", "gateways.Deleted"

	return []Operation{create, list, remove}
}

func TestFederatedManifestValidatesAndRoundTrips(t *testing.T) {
	m := federatedFixture(t)
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}

	data, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}

	decoded, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	want := m.Principals[0].Federated
	got := decoded.Principals[0].Federated

	if got == nil || got.Audience != want.Audience ||
		got.RoleColumn != want.RoleColumn ||
		got.AdminPermission != want.AdminPermission ||
		got.AdminResource != want.AdminResource ||
		!slices.Equal(got.Roles, want.Roles) ||
		!slices.Equal(got.Issuers, want.Issuers) {
		t.Fatalf("federated declaration was lost: %+v", got)
	}

	if !decoded.HasFederated() {
		t.Fatal("decoded manifest lost federated enrollment")
	}
}

func TestFederatedManifestRejections(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Manifest)
		want   string
	}{
		{"missing audience", func(m *Manifest) {
			m.Principals[0].Federated.Audience = ""
		}, "audience is required"},
		{"audience with whitespace", func(m *Manifest) {
			m.Principals[0].Federated.Audience = "two words"
		}, "audience is required"},
		{"issuer over http", func(m *Manifest) {
			m.Principals[0].Federated.Issuers = []string{
				"http://token.example.test",
			}
		}, "must be an absolute https URL"},
		{"issuer with credentials", func(m *Manifest) {
			m.Principals[0].Federated.Issuers = []string{
				"https://user:pass@token.example.test",
			}
		}, "must be an absolute https URL"},
		{"issuer with a query", func(m *Manifest) {
			m.Principals[0].Federated.Issuers = []string{
				"https://token.example.test/?a=b",
			}
		}, "must be an absolute https URL"},
		{"issuer repeated", func(m *Manifest) {
			m.Principals[0].Federated.Issuers = []string{
				"https://token.example.test", "https://token.example.test",
			}
		}, "repeated"},
		{"unknown role", func(m *Manifest) {
			m.Principals[0].Federated.Roles = []string{"no-such-role"}
		}, "unknown"},
		{"no roles", func(m *Manifest) {
			m.Principals[0].Federated.Roles = nil
		}, "roles requires"},
		{"repeated role", func(m *Manifest) {
			role := m.Roles[0].ID
			m.Principals[0].Federated.Roles = []string{role, role}
		}, "repeated"},
		{"no enroll operation", func(m *Manifest) {
			m.Operations = append(
				m.Operations[:len(m.Operations)-2],
				m.Operations[len(m.Operations)-1],
			)
			m.Endpoints = append(
				m.Endpoints[:len(m.Endpoints)-2],
				m.Endpoints[len(m.Endpoints)-1],
			)
		}, "federated enrollment but has no scope"},
		{"role column missing", func(m *Manifest) {
			m.Principals[0].Federated.RoleColumn = ""
		}, "role_column"},
		{"role column is the key column", func(m *Manifest) {
			m.Principals[0].Federated.RoleColumn = "public_key"
		}, "role_column must differ"},
		{"role column is the tenant column", func(m *Manifest) {
			m.Principals[0].Federated.RoleColumn = "org_id"
		}, "role_column must differ"},
		{"admin permission missing", func(m *Manifest) {
			m.Principals[0].Federated.AdminPermission = ""
		}, "admin_permission"},
		{"admin permission no role grants", func(m *Manifest) {
			m.Principals[0].Federated.AdminPermission = "gateways.nobody"
		}, "admin_permission"},
		{"admin resource missing", func(m *Manifest) {
			m.Principals[0].Federated.AdminResource = ""
		}, "admin_resource"},
		{"trust operation under a weaker permission", func(m *Manifest) {
			m.Operations[0].Permission = "audit.read"
		}, "trust admin resource"},
		{"trust operation on an item of the resource", func(m *Manifest) {
			m.Operations[0].Resource = "gateways.trust:item"
			m.Operations[0].Permission = "audit.read"
		}, "trust admin resource"},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			m := federatedFixture(t)
			if err := m.Validate(); err != nil {
				t.Fatal(err)
			}

			test.mutate(&m)

			err := m.Validate()
			if err == nil {
				t.Fatal("manifest was accepted")
			}

			if !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error %q does not mention %q", err, test.want)
			}
		})
	}
}

// A principal that declares nothing renders no federated surface, and the
// role column is protected only where federation declares it.
func TestFederatedSurfaceAbsentWithoutDeclaration(t *testing.T) {
	m := machineFixture(t)

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	for path, source := range files {
		if strings.Contains(path, "federat") ||
			strings.Contains(path, "machine_federation") ||
			strings.Contains(string(source), "Federat") ||
			strings.Contains(string(source), "pluto_machine_trust") {
			t.Fatalf("%s carries federated surface", path)
		}
	}

	for _, table := range m.Tables {
		if len(m.federatedColumns(table)) != 0 {
			t.Fatal("role column protected without federation")
		}
	}
}

func TestFederatedManagedRender(t *testing.T) {
	m := federatedFixture(t)

	first, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	second, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		machineFederatedFile,
		machineJWTFile,
		machineTrustFile,
		machineFederationMigration,
	} {
		if len(first[path]) == 0 {
			t.Fatalf("missing managed file %s", path)
		}

		if string(first[path]) != string(second[path]) {
			t.Fatalf("%s is not deterministic", path)
		}
	}

	storage := string(first[machineFederatedFile])
	for _, want := range []string{
		`"gateways.Gateway"`,
		`"https://gateways.example.test"`,
		`"https://token.example.test"`,
		`INSERT INTO \"gateways\" (\"org_id\", \"id\", \"public_key\", ` +
			`\"state\", \"role\")`,
		"FOR SHARE",
		"AND audience = ANY($3)",
		"if len(found) > maxTrustMatches {",
		"ON CONFLICT DO NOTHING",
		"func NewFederatedEnroller",
	} {
		if !strings.Contains(storage, want) {
			t.Fatalf("federated storage misses %q", want)
		}
	}

	verifier := string(first[machineJWTFile])
	if !strings.Contains(
		verifier,
		`var allowedAlgs = map[string]bool{"RS256": true, "ES256": true, `+
			`"EdDSA": true}`,
	) || strings.Contains(verifier, `"none": true`) {
		t.Fatal("the verifier algorithm allowlist changed")
	}

	migration := string(first[machineFederationMigration])
	for _, want := range []string{
		"FORCE ROW LEVEL SECURITY",
		"pluto_machine_trust_lookup",
		"pluto_machine_federated_jtis",
		"app.machine_trust_issuer",
		"PRIMARY KEY (principal, issuer, jti)",
	} {
		if !strings.Contains(migration, want) {
			t.Fatalf("federation migration misses %q", want)
		}
	}

	scope := string(first[scopeFile])
	for _, want := range []string{
		"func (t Tx) CreateTrust(",
		"func (t Tx) ListTrusts(",
		"func (t Tx) DeleteTrust(",
		"ErrTrustForbidden",
		"machinestore.TrustAdminAllowed(principal, t.scopeResource)",
		"if !t.trustAllowed(principal) {\n\t\treturn TrustEntry{}, ErrTrustForbidden",
		"if !t.trustAllowed(principal) {\n\t\treturn nil, ErrTrustForbidden",
	} {
		if !strings.Contains(scope, want) {
			t.Fatalf("scope misses %q", want)
		}
	}

	runtime := string(first[candidateRuntimeFile])
	if !strings.Contains(runtime, "machineauth.NewFederatedEnroller(") ||
		!strings.Contains(runtime, "Federation()") {
		t.Fatal("runtime does not compose the federated enroller")
	}

	// The root factory builds the trust transaction opener once; the shard of
	// the trust operations receives it as their TxDB port.
	shard := string(first[candidateShardPath("gateways")])
	if !strings.Contains(runtime, "trustDB := scope.NewDB(pool)") ||
		!strings.Contains(shard, "trustDB := b.trustDB") ||
		!strings.Contains(shard, "TxDB: trustDB,") {
		t.Fatal("trust operations are not wired to the shared trust DB")
	}

	for _, table := range m.Tables {
		if table.Name != "gateways" {
			continue
		}

		if !slices.Contains(m.protectedColumns(table), "role") {
			t.Fatal("the role column is not protected from authored SQL")
		}
	}
}

// The candidate profile already requires multi tenancy, so the federated
// check is a second line of defense and is exercised directly.
func TestFederatedRequiresTenantScopedPrincipal(t *testing.T) {
	m := federatedFixture(t)
	principal := m.Principals[0]

	var table Table

	for _, candidate := range m.Tables {
		if candidate.Name == principal.Table {
			table = candidate
		}
	}

	if err := principal.validateFederated(m, table); err != nil {
		t.Fatal(err)
	}

	single := m
	single.Capabilities.Tenancy = "single"

	if err := principal.validateFederated(single, table); err == nil ||
		!strings.Contains(err.Error(), "tenant-scoped principal") {
		t.Fatalf("single tenancy: %v", err)
	}

	table.TenantColumn = ""

	if err := principal.validateFederated(m, table); err == nil ||
		!strings.Contains(err.Error(), "tenant-scoped principal") {
		t.Fatalf("table without a tenant column: %v", err)
	}

	if err := validateMachineSystem(single); err == nil ||
		!strings.Contains(err.Error(), "federated enrollment requires") {
		t.Fatalf("machine system validation: %v", err)
	}
}

// Federated enrollment shows up in the agent documents and in the authored
// SQL checks only where it is declared.
func TestFederatedDocumentsAndSQLChecks(t *testing.T) {
	plain, err := Documents(machineFixture(t))
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(plain["AGENTS.md"]), "Federated enrollment") {
		t.Fatal("documents describe federation that is not declared")
	}

	federated, err := Documents(federatedFixture(t))
	if err != nil {
		t.Fatal(err)
	}

	agents := string(federated["AGENTS.md"])
	if !strings.Contains(agents, "Federated enrollment") {
		t.Fatal("documents omit the declared federation")
	}

	for _, want := range []string{
		`trust = "create"`,
		`"list"`,
		`"delete"`,
		"generated",
		"admin_resource",
		"idempotency",
		"fixed fields",
		`principal = "<federated principal id>"`,
		`response = "object"`,
	} {
		if !strings.Contains(agents, want) {
			t.Fatalf("generated AGENTS.md omits %q", want)
		}
	}

	for _, stale := range []string{
		"tx.CreateTrust",
		"tx.ListTrusts",
		"tx.DeleteTrust",
		"authored operations",
	} {
		if strings.Contains(agents, stale) {
			t.Fatalf("generated AGENTS.md still says %q", stale)
		}
	}

	candidate, err := os.ReadFile("../../docs/CANDIDATE.md")
	if err != nil {
		t.Fatal(err)
	}

	for _, stale := range []string{
		"tx.CreateTrust",
		"tx.ListTrusts",
		"tx.DeleteTrust",
		"`ListTrusts`",
	} {
		if strings.Contains(string(candidate), stale) {
			t.Fatalf("CANDIDATE.md still says %q", stale)
		}
	}

	for _, want := range []string{
		`trust = "create"`,
		"trustShapes",
		`principal = "<federated id>"`,
	} {
		if !strings.Contains(string(candidate), want) {
			t.Fatalf("CANDIDATE.md omits %q", want)
		}
	}

	protected := func(m Manifest) []string {
		for _, table := range sqlcheckConfig(t.TempDir(), m).Tables {
			if table.Name == "gateways" {
				return table.Protected
			}
		}

		return nil
	}

	if slices.Contains(protected(machineFixture(t)), "role") {
		t.Fatal("role column protected without federation")
	}

	if got := protected(federatedFixture(t)); !slices.Contains(got, "role") ||
		!slices.Contains(got, "public_key") || !slices.Contains(got, "state") {
		t.Fatalf("protected columns of a federated table: %v", got)
	}
}

// The federated files are managed, so a manifest that declares several
// federated principals must not push one past the line limit that pluto vet
// enforces on project files.
func TestFederatedManagedFilesStayWithinCeiling(t *testing.T) {
	m := federatedFixture(t)

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	data := dataFor(m, Endpoint{})
	views := federatedData(m)

	for index := range 8 {
		view := views[0]
		view.ID = view.ID + strings.Repeat("x", index+1)
		views = append(views, view)
	}

	data.Machine.Federated = views

	for path, name := range map[string]string{
		machineFederatedFile: "candidate_machine_federated.go",
		machineJWTFile:       "candidate_machine_jwt.go",
		machineTrustFile:     "candidate_machine_trust.go",
	} {
		source, err := render(name, data)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}

		files[path+".many"] = source
	}

	for path, source := range files {
		if lines := strings.Count(string(source), "\n"); lines > 1000 {
			t.Errorf("%s renders %d lines, over 1000", path, lines)
		}
	}
}
