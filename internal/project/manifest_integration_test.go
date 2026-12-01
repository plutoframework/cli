package project

import (
	"strings"
	"testing"
)

// integrationFixture extends the seam fixture with a service role, an
// integration principal marking group scim, and four custom-wire operations
// plus one default-envelope operation.
func integrationFixture(t *testing.T) Manifest {
	t.Helper()

	m := generatableSeamFixture(t)
	m.Capabilities.Tenancy = "multi"

	m.Roles = append(m.Roles, RoleContract{
		ID:          "scim_service",
		Name:        "SCIM client",
		Description: "Service role of the SCIM client.",
		Permissions: []string{"scim.users.read", "scim.users.write"},
	})
	m.Integrations = []Integration{{
		Name:   "scim",
		Role:   "scim_service",
		Groups: []string{"scim"},
	}}
	m.Models = append(
		m.Models,
		Model{ID: "scim.Stats", Fields: []string{"users:int64"}},
	)
	m.Operations = append(
		m.Operations,
		Operation{
			Group:          "scim",
			Action:         "ListUsers",
			Permission:     "scim.users.read",
			Idempotency:    "none",
			Body:           BodyAuthored,
			Wire:           WireCustom,
			Resource:       "scim.users",
			ResourcePolicy: "tenant",
		},
		Operation{
			Group:          "scim",
			Action:         "CreateUser",
			Permission:     "scim.users.write",
			Write:          true,
			Idempotency:    "exempt",
			ReplayReason:   "SCIM clients reconcile by userName.",
			Body:           BodyAuthored,
			Wire:           WireCustom,
			Resource:       "scim.users",
			ResourcePolicy: "tenant",
		},
		Operation{
			Group:          "scim",
			Action:         "Stats",
			Permission:     "scim.users.read",
			Idempotency:    "none",
			Body:           BodyAuthored,
			Resource:       "scim.users",
			ResourcePolicy: "tenant",
			Response:       ResponseObject,
			Output:         "scim.Stats",
		},
	)
	m.Endpoints = append(
		m.Endpoints,
		Endpoint{
			Group: "scim", Action: "ListUsers", Operation: "scim.ListUsers",
			Method: "GET", Path: "/scim/v2/Users", Name: "List users",
			Description: "SCIM user list.",
		},
		Endpoint{
			Group: "scim", Action: "CreateUser", Operation: "scim.CreateUser",
			Method: "POST", Path: "/scim/v2/Users", Name: "Create user",
			Description: "SCIM user creation.",
		},
		Endpoint{
			Group: "scim", Action: "Stats", Operation: "scim.Stats",
			Method: "GET", Path: "/scim/v2/Stats", Name: "Stats",
			Description: "Directory statistics in the default envelope.",
		},
	)

	if err := m.ApplyIntegrationGroups(); err != nil {
		t.Fatal(err)
	}

	return m
}

func TestIntegrationManifestValidatesAndRoundTrips(t *testing.T) {
	m := integrationFixture(t)
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}

	for _, operation := range m.Operations {
		if operation.Group == "scim" && operation.Auth != "integration:scim" {
			t.Fatalf("group marking was not applied: %+v", operation)
		}
	}

	data, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}

	decoded, err := Decode(data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}

	if len(decoded.Integrations) != 1 ||
		decoded.Integrations[0].Role != "scim_service" {
		t.Fatalf("integrations were lost: %+v", decoded.Integrations)
	}

	entry := decoded.Endpoints[len(decoded.Endpoints)-3]

	view, err := decoded.OperationEndpoint(entry)
	if err != nil || view.Service != "scim" || view.Wire != WireCustom ||
		view.Machine != "" || view.Permission != "scim.users.read" {
		t.Fatalf("integration endpoint was not resolved: %v %+v", err, view)
	}
}

func TestIntegrationManifestRejections(t *testing.T) {
	list := func(m *Manifest) *Operation {
		return &m.Operations[len(m.Operations)-3]
	}
	create := func(m *Manifest) *Operation {
		return &m.Operations[len(m.Operations)-2]
	}
	stats := func(m *Manifest) *Operation {
		return &m.Operations[len(m.Operations)-1]
	}

	cases := []struct {
		name   string
		mutate func(*Manifest)
		want   string
	}{
		{"single tenancy", func(m *Manifest) {
			m.Capabilities.Tenancy = "single"
		}, "tenancy"},
		{"bad name", func(m *Manifest) {
			m.Integrations[0].Name = "SCIM"
		}, "lowercase"},
		{"undeclared role", func(m *Manifest) {
			m.Integrations[0].Role = "nobody"
		}, "not a declared"},
		{"role without permissions", func(m *Manifest) {
			m.Roles[len(m.Roles)-1].Permissions = nil
		}, "grants no permission"},
		{"duplicate integration", func(m *Manifest) {
			m.Integrations = append(m.Integrations, m.Integrations[0])
		}, "duplicate integration"},
		{"unused integration", func(m *Manifest) {
			m.Integrations = append(m.Integrations, Integration{
				Name: "idle", Role: "scim_service",
			})
		}, "not used by any operation"},
		{"group without operations", func(m *Manifest) {
			m.Integrations[0].Groups = []string{"scim", "ghost"}
		}, "has no operations"},
		{"undeclared integration in auth", func(m *Manifest) {
			list(m).Auth = "integration:ghost"
		}, "undeclared integration"},
		{"permission not granted by the role", func(m *Manifest) {
			list(m).Permission = "audit.read"
		}, "not granted directly"},
		{"public integration route", func(m *Manifest) {
			list(m).Public = true
		}, "protected"},
		{"no tenant resource policy", func(m *Manifest) {
			list(m).ResourcePolicy = ""
		}, "resource_policy"},
		{"integration without authored body", func(m *Manifest) {
			list(m).Body = BodyGenerated
		}, "authored"},
		{"integration without endpoint", func(m *Manifest) {
			m.Endpoints = m.Endpoints[:len(m.Endpoints)-3]
			m.Endpoints = append(m.Endpoints, m.Endpoints[0])
		}, "exactly one"},
		{"default envelope write without exemption", func(m *Manifest) {
			stats(m).Write = true
			stats(m).Idempotency = "required"
			stats(m).Input = "scim.Stats"
			m.Endpoints[len(m.Endpoints)-1].Method = "POST"
		}, "exempt"},
		{"default envelope with path segment", func(m *Manifest) {
			m.Endpoints[len(m.Endpoints)-1].Path = "/scim/v2/Stats/{id}"
		}, "custom"},
		{"integration operation run by a job", func(m *Manifest) {
			m.Jobs = append(m.Jobs, Job{
				Operation: stats(m).ID(), Group: "scim", Action: "Stats",
				Kind: "scim.stats",
			})
		}, "cannot be run by job"},
		{"integration operation offered to an agent", func(m *Manifest) {
			m.Agents = append(m.Agents, Agent{
				Operation: stats(m).ID(), Group: "scim", Action: "Stats",
				Permission: "scim.users.read", Provider: "mock",
			})
		}, "cannot be offered to agent"},
		{"wire with models", func(m *Manifest) {
			list(m).Response = ResponseObject
			list(m).Output = "scim.Stats"
		}, "replaces the generated"},
		{"wire write needs exemption", func(m *Manifest) {
			create(m).Idempotency = "required"
		}, "idempotency"},
		{"wire unknown value", func(m *Manifest) {
			list(m).Wire = "raw"
		}, "wire must be"},
		{"wire on a read with POST", func(m *Manifest) {
			m.Endpoints[len(m.Endpoints)-3].Method = "POST"
		}, "does not match"},
		{"wire with two endpoints", func(m *Manifest) {
			extra := m.Endpoints[len(m.Endpoints)-3]
			extra.Action = "ListUsers"
			extra.Path = "/scim/v2/Other"
			m.Endpoints = append(m.Endpoints, extra)
		}, "exactly one"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := integrationFixture(t)
			tc.mutate(&m)

			err := m.Validate()
			if err == nil {
				t.Fatalf("%s was accepted", tc.name)
			}

			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s: want %q, got %v", tc.name, tc.want, err)
			}
		})
	}
}

func TestIntegrationRequiresDeclaration(t *testing.T) {
	m := integrationFixture(t)
	m.Integrations = nil

	err := m.Validate()
	if err == nil || !strings.Contains(err.Error(), "[[integrations]]") {
		t.Fatalf("an undeclared integration was accepted: %v", err)
	}
}

func TestWireWithoutIntegrationUsesTheUserPath(t *testing.T) {
	m := integrationFixture(t)
	m.Integrations = nil

	for index := range m.Operations {
		m.Operations[index].Auth = ""
	}

	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}

	files, err := Managed(m)
	if err != nil {
		t.Fatal(err)
	}

	gate := string(files["internal/operations/scim/listusers_gate_gen.go"])
	if !strings.Contains(gate, "access.Caller") ||
		!strings.Contains(gate, "scope.WireRequest") ||
		strings.Contains(gate, "ServiceCaller") {
		t.Fatalf("a user wire gate was not generated:\n%s", gate)
	}

	if _, found := files["internal/access/service_gen.go"]; found {
		t.Fatal("service access was generated without an integration")
	}
}

func TestIntegrationGenerationRendersTheGateAndTheWire(t *testing.T) {
	m := integrationFixture(t)

	files, err := Managed(m)
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		"internal/access/service_gen.go",
		"internal/transport/wire_gen.go",
		"db/migrations/091_integration_tokens.sql",
		"internal/operations/scim/listusers_gate_gen.go",
		"internal/operations/scim/listusers_workflow_gen.go",
		"internal/handlers/scim/listusers.go",
		"internal/handlers/scim/stats.go",
	} {
		if _, found := files[path]; !found {
			t.Fatalf("missing %s", path)
		}
	}

	checks := map[string][]string{
		"internal/operations/scim/listusers_gate_gen.go": {
			"caller.Principal() != ListUsersIntegration",
			"rbac.Scope{TenantID: caller.TenantID()}",
			"scope.WireResponse",
		},
		"internal/operations/scim/listusers_workflow_gen.go": {
			"scope.BindService(",
		},
		"internal/handlers/scim/listusers.go": {
			"access.ServiceCallerFromHTTP",
			"transport.WriteWire(",
			"transport.WireRequestHeader",
		},
		"internal/handlers/scim/stats.go": {
			"access.ServiceCallerFromHTTP",
			"transport.JSON(",
		},
		"internal/paths/scim_gen.go": {
			`Service:       "scim"`,
			`Wire:          "custom"`,
			"Authenticated: false",
		},
		"internal/transport/register.go": {
			"reg.Services.RequireService(invoke)",
		},
		"internal/access/service_gen.go": {
			`"scim": "scim_service"`,
			"RequireTenant: true",
		},
	}

	for path, wants := range checks {
		source := string(files[path])

		for _, want := range wants {
			if !strings.Contains(source, want) {
				t.Fatalf("%s misses %q:\n%s", path, want, source)
			}
		}
	}

	// Custom wire handlers never wrap the body in the default envelope.
	handler := string(files["internal/handlers/scim/listusers.go"])
	if strings.Contains(handler, "Response{Data") {
		t.Fatalf("the wire handler applies the default envelope:\n%s", handler)
	}
}

func TestDefaultEndpointsRenderWithoutIntegrationOrWire(t *testing.T) {
	files, err := Managed(generatableSeamFixture(t))
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		"internal/paths/endpoint.go",
		"internal/transport/register.go",
		"internal/api/openapi.go",
	} {
		source := string(files[path])

		for _, banned := range []string{
			"Services", "Service ", "Wire ", "RequireService",
			"integrationToken", "x-pluto-wire",
		} {
			if strings.Contains(source, banned) {
				t.Fatalf("%s renders %q without the feature", path, banned)
			}
		}
	}

	for _, path := range []string{
		"internal/access/service_gen.go",
		"internal/transport/wire_gen.go",
		"db/migrations/091_integration_tokens.sql",
	} {
		if _, found := files[path]; found {
			t.Fatalf("%s is generated without the feature", path)
		}
	}
}

func TestIntegrationTokenMigrationIsOptIn(t *testing.T) {
	if number := frameworkMigrationKeys["integration_tokens"]; number != "091" {
		t.Fatalf("integration tokens migrate as %q", number)
	}
}

func TestIntegrationGroupMarkingConflicts(t *testing.T) {
	m := integrationFixture(t)
	m.Integrations = append(m.Integrations, Integration{
		Name: "other", Role: "scim_service", Groups: []string{"scim"},
	})

	err := m.ApplyIntegrationGroups()
	if err == nil || !strings.Contains(err.Error(), "claimed by integrations") {
		t.Fatalf("two integrations claimed one group: %v", err)
	}

	m = integrationFixture(t)
	m.Operations[len(m.Operations)-1].Auth = "integration:other"

	err = m.ApplyIntegrationGroups()
	if err == nil || !strings.Contains(err.Error(), "marked for integration") {
		t.Fatalf("a group overrode an operation's own auth: %v", err)
	}

	m = integrationFixture(t)
	m.Operations[len(m.Operations)-1].Auth = "machine:gateways.Gateway"

	if err := m.ApplyIntegrationGroups(); err == nil {
		t.Fatal("a group overrode machine authentication")
	}
}
