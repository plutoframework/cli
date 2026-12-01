package project

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	tenantPluto = "github.com/plutoframework/"
	pinOIDC     = "v0.1.2-0.20261102065147-632011b2bd3c"
	pinOIDCPG   = "v0.1.2-0.20261102065147-632011b2bd3c"
)

// writeTenantOIDCModules adds the OIDC modules to a local auth checkout.
func writeTenantOIDCModules(t *testing.T, profile BoundaryProfile) {
	t.Helper()

	for _, relative := range tenantOIDCModules {
		directory := filepath.Join(
			profile.AuthSource,
			filepath.FromSlash(relative),
		)
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(
			filepath.Join(directory, "go.mod"),
			[]byte(
				"module github.com/plutoframework/pluto-auth/"+relative+
					"\n\ngo 1.25.5\n",
			),
			0o644,
		); err != nil {
			t.Fatal(err)
		}
	}
}

func tenantOIDCFixture(t *testing.T) Manifest {
	t.Helper()

	m := systemFixture(t)
	m.Boundary.Mode = "candidate"
	m.Capabilities.Tenancy = "multi"
	m.Capabilities.LocalCredentials = true
	m.Auth = &AuthSection{TenantOIDC: &AuthTenantOIDC{}}

	writeTenantOIDCModules(t, m.Boundary)

	return m
}

func TestAuthTenantOIDCValidation(t *testing.T) {
	if err := validateAuthTenantOIDC(tenantOIDCFixture(t)); err != nil {
		t.Fatal(err)
	}

	cases := map[string]func(*Manifest){
		"published profile": func(m *Manifest) {
			m.Boundary.Mode = ""
		},
		"single tenant": func(m *Manifest) {
			m.Capabilities.Tenancy = "single"
		},
		"no credentials": func(m *Manifest) {
			m.Capabilities.LocalCredentials = false
		},
		"bad providers permission": func(m *Manifest) {
			m.Auth.TenantOIDC.ProvidersPermission = "Manage SSO"
		},
		"bad policy permission": func(m *Manifest) {
			m.Auth.TenantOIDC.PolicyPermission = "policy"
		},
		"absolute success url": func(m *Manifest) {
			m.Auth.TenantOIDC.SuccessPath = "https://evil.example/"
		},
		"scheme relative success": func(m *Manifest) {
			m.Auth.TenantOIDC.SuccessPath = "//evil.example/"
		},
		"success with query": func(m *Manifest) {
			m.Auth.TenantOIDC.SuccessPath = "/home?next=/admin"
		},
		"success with backslash": func(m *Manifest) {
			m.Auth.TenantOIDC.SuccessPath = "/\\evil.example"
		},
	}

	for name, mutate := range cases {
		m := tenantOIDCFixture(t)
		mutate(&m)

		if err := validateAuthTenantOIDC(m); err == nil {
			t.Fatalf("%s was accepted", name)
		} else if !strings.Contains(err.Error(), "auth.tenant_oidc") {
			t.Fatalf("%s: unexpected error %v", name, err)
		}
	}

	// A declaration alone keeps the section legal.
	m := tenantOIDCFixture(t)
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestTenantOIDCPermissionsJoinTheCatalog(t *testing.T) {
	m := tenantOIDCFixture(t)

	if got := m.TenantOIDCPermissions(); len(got) != 2 ||
		got[0] != TenantOIDCProvidersPermission ||
		got[1] != TenantOIDCPolicyPermission {
		t.Fatalf("default permissions: %v", got)
	}

	m.Auth.TenantOIDC.PolicyPermission = TenantOIDCProvidersPermission

	if got := m.TenantOIDCPermissions(); len(got) != 1 {
		t.Fatalf("one shared permission expected: %v", got)
	}

	files, err := candidateManaged(tenantOIDCFixture(t))
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		`ID:          "sso.policy.manage"`,
		`ID:          "sso.providers.manage"`,
	} {
		if !strings.Contains(
			string(files["internal/access/permissions_gen.go"]),
			want,
		) {
			t.Fatalf("catalog lacks %s", want)
		}
	}

	// Roles may grant the new permissions.
	m = tenantOIDCFixture(t)
	m.Roles = append(m.Roles, RoleContract{
		ID:          "sso_admin",
		Name:        "SSO administrator",
		Description: "Manages tenant sign-in.",
		Permissions: []string{"sso.providers.manage", "sso.policy.manage"},
	})

	if err := ValidateManifestContracts(m); err != nil {
		t.Fatal(err)
	}
}

func TestCandidateTenantOIDCGeneration(t *testing.T) {
	m := tenantOIDCFixture(t)

	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		"internal/app/candidate_tenantoidc_gen.go",
		"internal/paths/tenantoidc.go",
		"internal/config/tenantoidc.go",
	} {
		if len(files[path]) == 0 {
			t.Fatalf("missing %s", path)
		}
	}

	// One gate instance reaches the store and the password lifecycle; the
	// composition builds it exactly once.
	gates := 0

	for _, source := range files {
		gates += strings.Count(string(source), "password.NewSignInGate(")
	}

	if gates != 1 {
		t.Fatalf("the composition builds %d sign-in gates, want 1", gates)
	}

	for path, wants := range map[string][]string{
		"internal/app/candidate_credentials_gen.go": {
			"authpostgres.WithSignInGate(tenant.gate)",
			"SignInGate:    tenant.gate",
			"tenant.handler(",
		},
		"internal/transport/credentials.go": {
			"lifecycle.SignInGate = dependencies.SignInGate",
		},
		"internal/auth/credentials/contract_gen.go": {
			"type TenantOIDC struct",
			"AdminEvents oidc.EventSink",
			"PasswordEvents password.EventSink",
		},
		"internal/app/candidate_tenantoidc_gen.go": {
			"TenantKey: s.tenant.TenantKey,",
			"RedirectURL:     s.tenant.RedirectURL,",
			"execution.SubjectID()",
			"gate.Within(",
			`"sso.providers.manage"`,
			`"sso.policy.manage"`,
			"tenant OIDC requires an authored",
		},
	} {
		source := string(files[path])
		for _, want := range wants {
			if !strings.Contains(source, want) {
				t.Fatalf("%s lacks %q", path, want)
			}
		}
	}

	// No generated handler takes a tenant, an actor or a redirect from the
	// request.
	generated := string(files["internal/app/candidate_tenantoidc_gen.go"])

	for _, forbidden := range []string{
		"X-Tenant-ID",
		"URL.Query()",
		"FormValue",
		"PostForm",
		"Header.Get(",
		"chi.URLParam",
		"Actor:  input",
		"input.TenantKey",
		"input.Actor",
	} {
		if strings.Contains(generated, forbidden) {
			t.Fatalf("tenant OIDC handlers read %q from the request", forbidden)
		}
	}

	paths := string(files["internal/paths/tenantoidc.go"])
	for _, forbidden := range []string{
		`json:"tenant`, `json:"actor`, "TenantKey",
	} {
		if strings.Contains(paths, forbidden) {
			t.Fatalf("the wire models carry %q", forbidden)
		}
	}

	if !strings.Contains(paths, `Permission:    "sso.providers.manage"`) ||
		!strings.Contains(paths, `Permission:    "sso.policy.manage"`) {
		t.Fatal("administration routes do not declare their permissions")
	}

	runtime, err := candidateRuntime(m)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"newCandidateTenantSSO(",
		"tenantSSO.administration(",
		"registerCandidateTenantAdmin(reg, tenantAdmin",
	} {
		if !strings.Contains(string(runtime), want) {
			t.Fatalf("runtime lacks %q", want)
		}
	}

	env := map[string][]byte{".env.example": []byte("# env\n")}
	addTenantOIDCEnvironment(m, env)

	if !strings.Contains(
		string(env[".env.example"]),
		"TENANT_OIDC_SECRET_KEY",
	) {
		t.Fatal("the environment example does not name the keys")
	}
}

// With the declaration off nothing of per-tenant OIDC is generated: the
// output is the output of the release before the declaration existed.
func TestTenantOIDCOffGeneratesNothing(t *testing.T) {
	plain := systemFixture(t)
	plain.Boundary.Mode = "candidate"
	plain.Capabilities.LocalCredentials = true

	files, err := candidateManaged(plain)
	if err != nil {
		t.Fatal(err)
	}

	for path, source := range files {
		for _, leaked := range []string{
			"SignInGate", "TenantOIDC", "tenant_oidc", "tenantoidc",
			"TenantSSO", "auth/sso",
		} {
			if strings.Contains(string(source), leaked) ||
				strings.Contains(path, leaked) {
				t.Fatalf("%q leaked into %s", leaked, path)
			}
		}
	}

	if got := plain.TenantOIDCPermissions(); got != nil {
		t.Fatalf("permissions without the declaration: %v", got)
	}

	proposed, err := ProposeTenantOIDCMigrations(t.TempDir(), plain, nil)
	if err != nil || proposed != nil {
		t.Fatalf("migrations proposed without the declaration: %v %v",
			proposed, err)
	}
}

func TestTenantOIDCWithDeviceKeepsTheOneGate(t *testing.T) {
	m := tenantOIDCFixture(t)
	m.Auth.Device = deviceFixture(t).Auth.Device

	files, err := candidateManaged(m)
	if err != nil {
		t.Fatal(err)
	}

	device := string(files["internal/app/candidate_device_gen.go"])
	if !strings.Contains(device, "func (s *deviceSessions) IssuanceGate()") {
		t.Fatal("the device overlay hides the gate its store enforces")
	}

	admin := string(files["internal/app/candidate_tenantoidc_gen.go"])
	if !strings.Contains(admin, "identity.Delegation()") {
		t.Fatal("a delegated client may administer sign-in")
	}
}

func TestProposeTenantOIDCMigrations(t *testing.T) {
	root := t.TempDir()
	migrations := filepath.Join(root, "db/migrations")

	if err := os.MkdirAll(migrations, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"001_initial.sql", "008_credentials.sql"} {
		if err := os.WriteFile(
			filepath.Join(migrations, name), []byte("-- x\n"), 0o644,
		); err != nil {
			t.Fatal(err)
		}
	}

	m := tenantOIDCFixture(t)

	proposed, err := ProposeTenantOIDCMigrations(root, m, nil)
	if err != nil {
		t.Fatal(err)
	}

	providers := string(proposed["db/migrations/009_oidc_providers.sql"])
	policies := string(proposed["db/migrations/010_tenant_policies.sql"])

	if !strings.Contains(providers, "pluto_auth_oidc_providers") ||
		!strings.Contains(providers, "sealed_secret bytea NOT NULL") ||
		!strings.Contains(policies, "pluto_auth_tenant_policies") ||
		len(proposed) != 4 {
		t.Fatalf("unexpected proposals: %v", proposed)
	}

	for _, path := range []string{
		"db/down/009_oidc_providers.sql",
		"db/down/010_tenant_policies.sql",
	} {
		if !strings.Contains(string(proposed[path]), "DROP TABLE") {
			t.Fatalf("missing reversal %s", path)
		}
	}

	// Migrations proposed in the same change keep numbers unique.
	taken := map[string][]byte{"db/migrations/009_other.sql": nil}

	shifted, err := ProposeTenantOIDCMigrations(root, m, taken)
	if err != nil || len(shifted["db/migrations/010_oidc_providers.sql"]) == 0 {
		t.Fatalf("numbering ignored the pending change: %v %v", shifted, err)
	}

	// Existing migrations are never proposed again or rewritten.
	for name, content := range map[string]string{
		"009_oidc_providers.sql":  "CREATE TABLE pluto_auth_oidc_providers ();",
		"010_tenant_policies.sql": "CREATE TABLE pluto_auth_tenant_policies ();",
	} {
		if err := os.WriteFile(
			filepath.Join(migrations, name), []byte(content), 0o644,
		); err != nil {
			t.Fatal(err)
		}
	}

	again, err := ProposeTenantOIDCMigrations(root, m, nil)
	if err != nil || again != nil {
		t.Fatalf("existing migrations proposed again: %v %v", again, err)
	}
}

func TestTenantOIDCRuntimeRoleGrantsProposedTables(t *testing.T) {
	root := t.TempDir()
	migrations := filepath.Join(root, "db/migrations")

	if err := os.MkdirAll(migrations, 0o755); err != nil {
		t.Fatal(err)
	}

	m := tenantOIDCFixture(t)
	m.Database.RuntimeRole = "app_runtime"

	proposed, err := ProposeTenantOIDCMigrations(root, m, nil)
	if err != nil {
		t.Fatal(err)
	}

	role, err := ProposeRuntimeRoleMigration(root, m, proposed)
	if err != nil {
		t.Fatal(err)
	}

	var sql string

	for _, source := range role {
		sql += string(source)
	}

	for _, table := range []string{
		"pluto_auth_oidc_providers", "pluto_auth_tenant_policies",
	} {
		if !strings.Contains(sql, "-- pluto-grant app_runtime "+table) {
			t.Fatalf("the runtime role is not granted %s:\n%s", table, sql)
		}
	}
}

func TestTenantOIDCCredentialSeamMayImportOIDCEvents(t *testing.T) {
	const oidc = "github.com/plutoframework/pluto-auth/methods/oidc"

	if candidateSeamImportAllowed(oidc, "example.com/app", false) {
		t.Fatal("the OIDC package is open without the declaration")
	}

	if !candidateSeamImportAllowed(oidc, "example.com/app", true) {
		t.Fatal("the declared OIDC event sink cannot be named")
	}

	for _, path := range []string{
		oidc + "/oidchttp",
		"github.com/plutoframework/pluto-auth",
		"github.com/plutoframework/pluto-auth/stores/postgres/oidc",
	} {
		if candidateSeamImportAllowed(path, "example.com/app", true) {
			t.Fatalf("%s is reachable from the seam", path)
		}
	}
}

func TestTenantOIDCBindsItsModules(t *testing.T) {
	profile := pinnedProfileFixture()

	// Unrequested OIDC pins are accepted and verified when present.
	withModules := clonePins(profile)
	withModules.Pins[tenantPluto+"pluto-auth/methods/oidc"] = pinOIDC
	withModules.Pins[tenantPluto+"pluto-auth/stores/postgres/oidc"] = pinOIDCPG

	if _, err := CandidatePins(withModules); err != nil {
		t.Fatal(err)
	}

	// Declared per-tenant OIDC needs both pinned.
	if _, err := CandidatePins(profile.WithTenantOIDC(true)); err == nil ||
		!strings.Contains(err.Error(), "methods/oidc") {
		t.Fatalf("pins without the OIDC modules accepted: %v", err)
	}

	pins, err := CandidatePins(withModules.WithTenantOIDC(true))
	if err != nil || len(pins) != 11 {
		t.Fatalf("pins=%v err=%v", pins, err)
	}

	// An older commit of the OIDC modules cannot be mixed in.
	older := clonePins(withModules)
	older.Pins[tenantPluto+"pluto-auth/methods/oidc"] = "v0.1.2-0.20250101000000-aaaaaaaaaaaa"

	if _, err := CandidatePins(older.WithTenantOIDC(true)); err == nil ||
		!strings.Contains(err.Error(), "different commits") {
		t.Fatalf("mixed commits accepted: %v", err)
	}

	// A local checkout must contain the modules.
	source := boundaryProfileFixture(t).WithTenantOIDC(true)
	if _, err := CandidateReplacements(source); err == nil {
		t.Fatal("a checkout without the OIDC modules was accepted")
	}

	writeTenantOIDCModules(t, source)

	replacements, err := CandidateReplacements(source)
	if err != nil || len(replacements) != 11 {
		t.Fatalf("replacements=%v err=%v", replacements, err)
	}

	// Without the declaration the replacement set is unchanged.
	source.TenantOIDC = false

	replacements, err = CandidateReplacements(source)
	if err != nil || len(replacements) != 9 {
		t.Fatalf("replacements=%v err=%v", replacements, err)
	}
}

func TestTenantOIDCReservesAdministrationRoutes(t *testing.T) {
	for path, reserved := range map[string]bool{
		"/sso/provider":               true,
		"/sso/provider/rotate-secret": true,
		"/sso/provider/{id}":          true,
		"/sso/policy":                 true,
		"/sso/other":                  false,
		"/sso":                        false,
		"/orgs":                       false,
	} {
		if got := tenantOIDCReservedPath(path); got != reserved {
			t.Fatalf("%s reserved=%v, want %v", path, got, reserved)
		}
	}

	m := tenantOIDCFixture(t)
	index := -1

	for i, entry := range m.Endpoints {
		if entry.ResourceSource == "" {
			index = i

			break
		}
	}

	if index < 0 {
		t.Fatal("fixture declares no plain endpoint")
	}

	m.Endpoints[index].Path = "/sso/policy"

	if err := m.Validate(); err == nil ||
		!strings.Contains(err.Error(), "reserved") {
		t.Fatalf("declared /sso/policy accepted: %v", err)
	}

	// Without the declaration the path stays available.
	m.Auth = nil

	if err := m.Validate(); err != nil &&
		strings.Contains(err.Error(), "reserved") {
		t.Fatalf("path reserved without the declaration: %v", err)
	}
}

func TestOptionalOIDCReplacementsSurviveUndeclared(t *testing.T) {
	profile := boundaryProfileFixture(t)

	// pluto init --candidate-tenant-oidc with sources binds the OIDC modules
	// before [auth.tenant_oidc] is declared.
	profile.TenantOIDC = true
	writeTenantOIDCModules(t, profile)

	current, err := ConfigureBoundaryModules(
		profile,
		false,
		[]byte(boundaryBaseModule),
	)
	if err != nil {
		t.Fatal(err)
	}

	// The declaration is absent, so the profile no longer binds them.
	profile.TenantOIDC = false

	again, err := ConfigureBoundaryModules(profile, false, current)
	if err != nil {
		t.Fatalf("declaration-off project rejected: %v", err)
	}

	if !bytes.Equal(current, again) {
		t.Fatal("declaration-off configuration rewrote go.mod")
	}

	// A replacement outside the declared checkout is still refused.
	elsewhere := t.TempDir()
	rewritten := strings.Replace(
		string(current),
		filepath.Join(profile.AuthSource, "methods", "oidc"),
		elsewhere,
		1,
	)

	if rewritten == string(current) {
		t.Fatal("fixture go.mod does not replace the OIDC method module")
	}

	if _, err := ConfigureBoundaryModules(
		profile,
		false,
		[]byte(rewritten),
	); err == nil {
		t.Fatal("replacement outside the declared source accepted")
	}
}
