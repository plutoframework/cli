package project

import (
	"bytes"
	"embed"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"
)

//go:embed templates/*
var templates embed.FS

// quotedString matches an interpreted Go string literal.
var quotedString = regexp.MustCompile(`"(?:\\.|[^"\\])*"`)

type templateData struct {
	Manifest             Manifest
	MaxAttempts          int
	Resource             ResourceContract
	Contract             OperationContract
	ContractOperations   []OperationContract
	ContractEffects      []EffectContract
	Candidate            bool
	Module, Name, Prefix string
	Multi                bool
	OIDC                 bool
	LocalCredentials     bool
	CacheBackend         string
	Valkey               bool
	Development
	Endpoint
	Symbol          string
	JobKind         string
	OperationGroup  string
	OperationAction string
	AgentProvider   string
	Params          []string
	Body            bool
	TestPath        string

	// Authored-body seam views; see candidate_authored.go.
	Authored      authoredOp
	AuthoredGroup authoredGroupView

	// Machine identity view; see candidate_machine.go.
	Machine machineView

	// System lookup views; see candidate_system.go.
	Lookup       Lookup
	KeyGoName    string
	LookupQuery  string
	LookupBind   string
	LookupFields []string

	// Outbound delivery views; see candidate_delivery.go.
	Delivery    deliveryView
	Deliveries  []deliveryView
	DeliveryEnv bool

	// Auth event hook constants; see manifest_authevents.go.
	LoginKind     string
	OIDCLoginKind string
	LogoutKind    string
	MaxTenants    int
}

func dataFor(m Manifest, e Endpoint) templateData {
	cacheBackend := m.Capabilities.Cache
	if cacheBackend == "" {
		cacheBackend = "none"
	}

	params := []string{}

	testPath := e.Path
	for _, part := range strings.Split(e.Path, "/") {
		if strings.HasPrefix(part, "{") {
			params = append(params, strings.Trim(part, "{}"))
			testPath = strings.ReplaceAll(testPath, part, "test-value")
		}
	}

	return templateData{
		Manifest:         m,
		Candidate:        m.Boundary.Mode == "candidate",
		Module:           m.Project.Module,
		Name:             m.Project.Name,
		Prefix:           m.Project.EnvPrefix,
		Multi:            m.Capabilities.Tenancy == "multi",
		LocalCredentials: m.Capabilities.LocalCredentials,
		OIDC:             m.Capabilities.OIDC,
		CacheBackend:     cacheBackend,
		Valkey:           cacheBackend == "valkey",
		Development:      m.Development,
		Endpoint:         e,
		Symbol:           symbol(e),
		Params:           params,
		Body: e.Method == "POST" || e.Method == "PUT" ||
			e.Method == "PATCH",
		TestPath:      testPath,
		LoginKind:     AuthEventLogin,
		OIDCLoginKind: AuthEventOIDCLogin,
		LogoutKind:    AuthEventLogout,
		MaxTenants:    maxAuthEventTenants,
	}
}

func symbol(e Endpoint) string {
	if e.Group == "" {
		return ""
	}

	return strings.ToUpper(e.Group[:1]) + e.Group[1:] + e.Action
}

func render(name string, data templateData) ([]byte, error) {
	source, err := templates.ReadFile("templates/" + name + ".tmpl")
	if err != nil {
		return nil, err
	}

	return renderSource(name, source, data)
}

// Documents renders the agent-facing documents (README.md and AGENTS.md).
// They are authored after creation, so only pristine copies are refreshed.
func Documents(m Manifest) (map[string][]byte, error) {
	return documents(m, nil)
}

// DocumentsFromTemplates renders the same documents from template sources
// recorded from an earlier CLI, keyed by document name. A missing source is
// skipped.
func DocumentsFromTemplates(
	m Manifest,
	sources map[string][]byte,
) (map[string][]byte, error) {
	return documents(m, sources)
}

func documents(
	m Manifest,
	sources map[string][]byte,
) (map[string][]byte, error) {
	files := map[string][]byte{}

	for _, name := range []string{"README.md", "AGENTS.md"} {
		var (
			data []byte
			err  error
		)

		if sources == nil {
			data, err = render(name, dataFor(m, Endpoint{}))
		} else if source, ok := sources[name]; ok {
			data, err = renderSource(name, source, dataFor(m, Endpoint{}))
		} else {
			continue
		}

		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}

		files[name] = data
	}

	return files, nil
}

func renderSource(
	name string,
	source []byte,
	data templateData,
) ([]byte, error) {
	tmpl, err := template.New(name).
		Funcs(template.FuncMap{"q": strconv.Quote, "upperFirst": func(
			value string,
		) string {
			if value == "" {
				return ""
			}

			return strings.ToUpper(value[:1]) + value[1:]
		}, "lowerFirst": func(value string) string {
			if value == "" {
				return ""
			}

			return strings.ToLower(value[:1]) + value[1:]
		}}).
		Parse(string(source))
	if err != nil {
		return nil, err
	}

	var out bytes.Buffer
	if err := tmpl.Execute(&out, data); err != nil {
		return nil, err
	}

	if strings.HasSuffix(name, ".go") {
		return formatGenerated(out.Bytes(), data.Module)
	}

	return out.Bytes(), nil
}

// Managed derives only files wholly owned by the generator. User source files
// are created once and never edited. No string replacement of user code occurs.
func Managed(m Manifest) (map[string][]byte, error) {
	if m.Boundary.Mode == "candidate" {
		return candidateManaged(m)
	}

	return managedPublished(m)
}

func managedPublished(m Manifest) (map[string][]byte, error) {
	resolved := []Endpoint{}

	for _, entry := range m.Endpoints {
		view, err := m.OperationEndpoint(entry)
		if err != nil {
			return nil, err
		}

		resolved = append(resolved, view)
	}

	m.Endpoints = resolved
	files := map[string][]byte{}

	workerRuntime, err := render("worker_runtime.go", dataFor(m, Endpoint{}))
	if err != nil {
		return nil, err
	}

	files["internal/app/worker_runtime_gen.go"] = workerRuntime

	authorization, err := render("authorization.go", dataFor(m, Endpoint{}))
	if err != nil {
		return nil, err
	}

	files["internal/access/authorization_gen.go"] = authorization

	for _, operation := range m.Operations {
		source, err := render(
			"operation_gate.go",
			dataFor(m, operation.Endpoint()),
		)
		if err != nil {
			return nil, err
		}

		files["internal/operations/"+operation.Group+"/"+strings.ToLower(
			operation.Action,
		)+"_gate_gen.go"] = source
	}

	for _, endpoint := range m.Endpoints {
		source, err := render("handler.go", dataFor(m, endpoint))
		if err != nil {
			return nil, err
		}

		files["internal/handlers/"+endpoint.Group+"/"+strings.ToLower(
			endpoint.Action,
		)+".go"] = source
	}

	agentFiles, err := managedAgents(m)
	if err != nil {
		return nil, err
	}

	for path, source := range agentFiles {
		files[path] = source
	}

	jobFiles, err := managedJobs(m)
	if err != nil {
		return nil, err
	}

	for path, source := range jobFiles {
		files[path] = source
	}

	dependencies, err := jobDependencies(m)
	if err != nil {
		return nil, err
	}

	files["internal/background/dependencies.go"] = dependencies

	jobs, err := jobRegistry(m)
	if err != nil {
		return nil, err
	}

	files["internal/background/handlers_gen.go"] = jobs
	for path, source := range jobKinds(m) {
		files[path] = source
	}

	permissions, err := permissionDeclarations(m)
	if err != nil {
		return nil, err
	}

	files["internal/access/permissions_gen.go"] = permissions

	groups := map[string][]Endpoint{}
	for _, e := range m.Endpoints {
		groups[e.Group] = append(groups[e.Group], e)
	}

	names := []string{}
	for name := range groups {
		names = append(names, name)
	}

	sort.Strings(names)

	var catalog, composition, definitions strings.Builder
	catalog.WriteString(
		"package paths\nfunc All() []Endpoint { return []Endpoint{\nHealth,\n" +
			"GetFeatures,\nGetSession,\nDeleteSession,\n",
	)
	composition.WriteString(
		"package app\nimport (\n" + strconv.Quote(
			m.Project.Module+"/internal/transport",
		) + "\n",
	)

	for _, name := range names {
		composition.WriteString(
			name + "handlers " + strconv.Quote(
				m.Project.Module+"/internal/handlers/"+name,
			) + "\n",
		)
	}

	composition.WriteString(
		")\nfunc RegisterGenerated(reg transport.Registrar,dependencies " +
			"Dependencies) {\n",
	)

	featureMap := map[string]bool{}

	for _, name := range names {
		var paths, register strings.Builder
		paths.WriteString(
			"package paths\nimport (" + strconv.Quote(
				m.Project.Module+"/internal/models/"+name,
			) + "\n" + strconv.Quote(
				m.Project.Module+"/internal/access",
			) + ")\n",
		)
		register.WriteString(
			"package " + name + "\nimport " + strconv.Quote(
				m.Project.Module+"/internal/transport",
			) + "\n\ntype Operations struct {\n",
		)

		for _, endpoint := range groups[name] {
			fmt.Fprintf(
				&register,
				"%s %sOperations\n",
				endpoint.Action,
				endpoint.Action,
			)
		}

		register.WriteString(
			"}\nfunc Register(reg transport.Registrar,operations Operations," +
				"bodyLimit int64) {\n",
		)
		fmt.Fprintf(
			&composition,
			"%shandlers.Register(reg,%shandlers.Operations{\n",
			name,
			name,
		)

		for _, e := range groups[name] {
			d := dataFor(m, e)

			request := "nil"
			query := ""

			if authored, ok := m.Operation(e.Operation); ok &&
				authored.usesSeamWire() {
				query = seamPathQuery(authored)

				if authored.Scope == ScopeProvision {
					query += "SessionOnly:true,\n"
				}

				if authored.isMachine() {
					query += fmt.Sprintf(
						"Machine:%q,\n",
						authored.MachinePrincipal(),
					)
				}
			}

			if d.Body || authoredWriteBody(m, e) {
				request = e.Group + "." + e.Action + "Request{}"

				if bound, ok := m.Operation(e.Operation); ok &&
					len(bound.Path) != 0 {

					// The wire body is the declared model, not the request
					// that also carries the path parameters.
					request = "nil"
					if bound.Input != "" {
						request = e.Group + "." + e.Action + "Body{}"
					}
				}
			}

			response := e.Group + "." + e.Action + "Response{}"

			if bound, ok := m.Operation(e.Operation); ok {
				if bound.isIntegration() {
					query += fmt.Sprintf(
						"Service:%q,\n",
						bound.IntegrationName(),
					)
				}

				// A custom wire has no generated models: the body reads the
				// raw request and returns the whole response.
				if bound.isWire() {
					query += fmt.Sprintf("Wire:%q,\n", bound.Wire)
					request, response = "nil", "nil"
				}
			}

			if streamed, ok := m.Operation(e.Operation); ok &&
				streamed.isStream() {
				spec, err := streamPathSpec(m, streamed, e)
				if err != nil {
					return nil, err
				}

				query += spec
				response = "nil"
			}

			fmt.Fprintf(
				&paths,
				"var %s = Endpoint{\nID:%q,\nName:%q,\nDescription:%q,\n"+
					"Method:%q,\nPath:%q,\nAuthenticated:%t,\n"+
					"Permission:access.%sPermission,\nFeature:%q,\n"+
					"Request:%s,\nResponse:%s,\n"+
					"SuccessStatus:200,\nCollection:%t,\nIdempotent:%t,\n"+
					"%s}\n",
				d.Symbol,
				e.Group+"."+e.Action,
				e.Name,
				e.Description,
				e.Method,
				e.Path,
				!e.Public && e.Machine == "" && e.Service == "",
				d.Symbol,
				e.Feature,
				request,
				response,
				e.Collection,
				e.RequiresIdempotency(),
				query,
			)
			fmt.Fprintf(&catalog, "%s,\n", d.Symbol)
			fmt.Fprintf(
				&register,
				"Register%s(reg,operations.%s,bodyLimit)\n",
				e.Action,
				e.Action,
			)
			fmt.Fprintf(
				&composition,
				"%s:new%s(dependencies),\n",
				e.Action,
				d.Symbol,
			)

			if e.Feature != "" {
				featureMap[e.Feature] = e.ClientVisible
			}
		}

		register.WriteString("}\n")

		pathsSource := paths.String()

		// A group of custom wire endpoints has no generated models: the
		// catalog then never names the group's models package.
		_, body, _ := strings.Cut(pathsSource, ")\n")
		if !strings.Contains(
			quotedString.ReplaceAllString(body, `""`),
			name+".",
		) {
			pathsSource = strings.Replace(
				pathsSource,
				strconv.Quote(m.Project.Module+"/internal/models/"+name)+"\n",
				"",
				1,
			)
		}

		files["internal/paths/"+name+"_gen.go"] = []byte(pathsSource)
		files["internal/handlers/"+name+"/register_gen.go"] = []byte(
			register.String(),
		)

		composition.WriteString("},dependencies.Config.Server.BodyLimit)\n")
	}

	if m.Capabilities.LocalCredentials {
		catalog.WriteString(
			"Enroll,\nRequestVerification,\nVerifyEmail,\nSignIn,\n" +
				"RequestRecovery,\nResetPassword,\nLogout,\n",
		)
	}

	if m.Capabilities.OIDC {
		catalog.WriteString("OIDCBegin,\nOIDCCallback,\nOIDCProviders,\n")
	}

	if m.DeviceOn() {
		catalog.WriteString(
			"DeviceCode,\nDeviceToken,\nDeviceRevoke,\nDeviceRequest,\n" +
				"DeviceApprove,\nDeviceDeny,\nDeviceGrants,\nDeviceRevokeGrant,\n",
		)
	}

	if m.TenantOIDCOn() {
		catalog.WriteString(
			"TenantOIDCBegin,\nTenantOIDCCallback,\nTenantSSOProviderGet,\n" +
				"TenantSSOProviderCreate,\nTenantSSOProviderUpdate,\n" +
				"TenantSSOProviderRotate,\nTenantSSOProviderDisable,\n" +
				"TenantSSOProviderEnable,\nTenantSSOProviderDelete,\n" +
				"TenantSSOPolicyGet,\nTenantSSOPolicySet,\n",
		)
	}

	catalog.WriteString("}\n}\n")
	composition.WriteString("}\n")
	definitions.WriteString(
		"package features\nfunc Declarations() []Definition { return " +
			"[]Definition{\n",
	)

	keys := []string{}
	for key := range featureMap {
		keys = append(keys, key)
	}

	sort.Strings(keys)

	for _, key := range keys {
		fmt.Fprintf(
			&definitions,
			"{Key:%q,ClientVisible:%t,Default:false},\n",
			key,
			featureMap[key],
		)
	}

	definitions.WriteString("}\n}\n")

	files["internal/paths/catalog_gen.go"] = []byte(catalog.String())
	files["internal/features/declarations_gen.go"] = []byte(
		definitions.String(),
	)

	files["internal/app/routes_gen.go"] = []byte(composition.String())
	for path, source := range files {
		formatted, err := formatGenerated(source, m.Project.Module)
		if err != nil {
			return nil, fmt.Errorf("generate %s: %w", path, err)
		}

		files[path] = append(
			[]byte("// Code generated by pluto; DO NOT EDIT.\n"),
			formatted...)
	}

	return files, nil
}

func EndpointFiles(m Manifest, e Endpoint) (map[string][]byte, error) {
	if m.Boundary.Mode == "candidate" {
		return map[string][]byte{}, nil
	}

	view, err := m.OperationEndpoint(e)
	if err != nil {
		return nil, err
	}

	e = view
	files := map[string][]byte{}

	source, err := render("handler_test.go", dataFor(m, e))
	if err != nil {
		return nil, err
	}

	files[filepath.ToSlash(
		filepath.Join(
			"internal",
			"handlers",
			e.Group,
			strings.ToLower(
				e.Action,
			)+"_test.go",
		),
	)] = source

	binding, err := render("binding.go", dataFor(m, e))
	if err != nil {
		return nil, err
	}

	files[filepath.Join(
		"internal",
		"app",
		e.Group+"_"+strings.ToLower(
			e.Action,
		)+".go",
	)] = binding

	return files, nil
}

func InitialFiles(m Manifest) (map[string][]byte, error) {
	files, err := Managed(m)
	if err != nil {
		return nil, err
	}

	layout := map[string]string{
		"cmd/api/telemetry.go":                       "telemetry_main.go",
		"cmd/api/telemetry_test.go":                  "telemetry_test.go",
		"docs/TELEMETRY.md":                          "telemetry.md",
		"internal/caching/cache.go":                  "cache.go",
		"cmd/worker/main.go":                         "worker_main.go",
		"internal/app/worker.go":                     "worker.go",
		"db/migrations/005_jobs.sql":                 "jobs_schema.sql",
		"internal/access/policy.go":                  "policy.go",
		"internal/access/memberships.go":             "memberships.go",
		"internal/transport/pagination.go":           "pagination.go",
		"internal/transport/idempotency.go":          "idempotency.go",
		"db/migrations/003_idempotency.sql":          "idempotency_schema.sql",
		"internal/transport/sessions.go":             "sessions.go",
		"internal/transport/session_routes.go":       "session_routes.go",
		"internal/transport/sessions_test.go":        "sessions_test.go",
		"db/migrations/002_auth_sessions.sql":        "auth_schema.sql",
		"internal/access/roles.go":                   "roles.go",
		"internal/domain/principal.go":               "domain.go",
		"internal/features/features.go":              "features.go",
		"internal/config/config.go":                  "config.go",
		"internal/paths/endpoint.go":                 "endpoint.go",
		"internal/transport/recovery_test.go":        "recovery_test.go",
		"internal/transport/recovery.go":             "recovery.go",
		"internal/transport/security.go":             "security.go",
		"internal/transport/security_test.go":        "security_test.go",
		"internal/transport/http.go":                 "http.go",
		"internal/transport/register.go":             "register.go",
		"internal/app/dependencies.go":               "dependencies.go",
		"internal/app/app.go":                        "app.go",
		"internal/storage/postgres/db/db.go":         "sqlc_db.go",
		"internal/storage/postgres/db/models.go":     "sqlc_models.go",
		"internal/storage/postgres/db/schema.sql.go": "sqlc_schema.sql.go",
		"internal/storage/postgres/pool.go":          "postgres.go",
		"cmd/api/main.go":                            "main.go",
		"internal/api/schema.go":                     "schema.go",
		"internal/api/schema_test.go":                "schema_test.go",
		"internal/api/openapi.go":                    "openapi.go",
		"cmd/openapi/main.go":                        "openapi_main.go",
		"internal/transport/http_test.go":            "http_test.go",
		"internal/app/app_test.go":                   "app_test.go",
		"internal/config/config_test.go":             "config_test.go",
		"README.md":                                  "README.md",
		"AGENTS.md":                                  "AGENTS.md",
	}
	if m.Capabilities.LocalCredentials {
		layout["internal/transport/credentials.go"] = "credentials.go"
		layout["internal/paths/credentials.go"] = "credentials_paths.go"
		layout["cmd/api/credentials.go"] = "credentials_main.go"
		layout["db/migrations/004_local_credentials.sql"] = "credentials_" +
			"schema.sql"
		layout["db/migrations/006_authentication.sql"] = "authentication_" +
			"schema.sql"
		layout["db/migrations/007_external_accounts.sql"] = "external_" +
			"accounts.sql"
	}

	if m.Capabilities.OIDC {
		layout["cmd/api/oidc.go"] = "oidc_main.go"
		layout["internal/config/oidc.go"] = "oidc_config.go"
		layout["internal/paths/oidc.go"] = "oidc_paths.go"
	}

	for path, name := range layout {
		if m.Boundary.Mode == "candidate" {
			if _, exists := files[path]; exists {
				continue
			}

			if strings.HasSuffix(path, ".go") {
				continue
			}
		}

		data, err := render(name, dataFor(m, Endpoint{}))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}

		files[path] = data
	}

	if m.Boundary.Mode == "candidate" && m.Capabilities.LocalCredentials {
		seam, err := render(
			"candidate_integrations_seam.go",
			dataFor(m, Endpoint{}),
		)
		if err != nil {
			return nil, err
		}

		files[CandidateCredentialSeam] = seam
	}

	for path, data := range ToolFiles(m) {
		if _, managed := files[path]; managed &&
			(path == "sqlc.yaml" || path == ".golangci.yml") &&
			m.Boundary.Mode == "candidate" {
			continue
		}

		files[path] = data
	}

	if m.Boundary.Mode == "candidate" {
		stubs, err := AuthoredAdapterStubs(m)
		if err != nil {
			return nil, err
		}

		for path, data := range stubs {
			files[path] = data
		}
	}

	files["go.mod"], err = AdoptBoundaryModules(
		m.BoundaryBindings(),
		len(m.Agents) > 0,
		files["go.mod"],
	)
	if err != nil {
		return nil, err
	}

	if m.Boundary.Mode == "candidate" {
		applyFrameworkMigrations(m, files)
	}

	manifest, err := Encode(m)
	if err != nil {
		return nil, err
	}

	files["pluto.toml"] = manifest
	files["openapi/openapi.json"] = []byte("{}\n")

	return files, nil
}
