package project

import (
	"bytes"
	"fmt"
)

// candidateRuntimeFile is the root of the generated runtime factory: the
// runtime types, the constructor and the shared dependencies. The operation
// wiring of every group lives in its own shard; see candidate_shard.go.
const candidateRuntimeFile = "internal/app/candidate_runtime_gen.go"

// candidateRuntime renders the root factory file. It composes the shared
// dependencies once and calls one generated builder per operation group.
func candidateRuntime(m Manifest) ([]byte, error) {
	var source bytes.Buffer

	local := m.Capabilities.LocalCredentials

	shared, err := candidateSharedUsage(m)
	if err != nil {
		return nil, err
	}

	// The federated enroller is always composed: the runtime exposes it
	// through Federation() whether or not a group wiring names it.
	federated := m.HasMachine() && m.HasFederated()
	if federated {
		shared["machineEnroller"] = true
	}

	authoredGroups := map[string]bool{}

	for _, operation := range m.Operations {
		if operation.isAuthored() {
			authoredGroups[operation.Group] = true
		}
	}

	source.WriteString(`
type CandidateOperations struct {
`)

	for _, operation := range m.Operations {
		fmt.Fprintf(
			&source,
			`%s %soperations.%sBoundary
`,
			symbol(operation.Endpoint()),
			operation.Group,
			operation.Action,
		)
	}

	source.WriteString(
		`}

type CandidateRuntime struct {
	Operations              CandidateOperations
	candidateRuntimeManager *auth.Manager
	candidateRuntimeHandler http.Handler
	candidateRuntimePool    *pgxpool.Pool
	candidateRuntimeLogger  *slog.Logger
`,
	)

	source.WriteString(federationField(m) + integrationField(m) + "}\n" +
		federationAccessor(m) + integrationAccessor(m))

	source.WriteString(
		`
// candidateBuild is what the constructor hands every group builder: the
// shared dependencies, composed once. A group shard never constructs its
// own pool, policy or authentication.
type candidateBuild struct {
	runtime        *CandidateRuntime
	pool           *pgxpool.Pool
	store          cache.Store
	environment    string
	destinations   map[string]string
	policy         *rbac.Policy
	authorizer     *rbac.Authorizer
	authentication transport.Authentication
	memberships    *identity.Memberships
`,
	)

	if shared["adapters"] {
		source.WriteString("\tadapters AuthoredAdapters\n")
	}

	if shared["machineVerifier"] {
		source.WriteString("\tmachineVerifier *machineauth.Verifier\n")
	}

	if federated {
		source.WriteString(
			"\tmachineEnroller *machineauth.FederatedEnroller\n",
		)
	} else if shared["machineEnroller"] {
		source.WriteString("\tmachineEnroller *machineauth.Enroller\n")
	}

	if shared["trustDB"] {
		source.WriteString("\ttrustDB scope.DB\n")
	}

	source.WriteString("}\n\n")
	source.WriteString(
		`func (r *CandidateRuntime) Handler() http.Handler {
	return r.candidateRuntimeHandler
}

func (r *CandidateRuntime) WithSession(
	ctx context.Context,
	credential, tenant string,
	run func(context.Context, access.Caller) error,
) error {
	if r == nil {
		return errors.New("nil runtime")
	}

	return access.WithSession(
		ctx,
		r.candidateRuntimeManager,
		credential,
		tenant,
		run,
	)
}
`,
	)

	if local {
		source.WriteString(
			`// NewCandidateRuntime owns the only credential session issuer. Its
// password/OIDC manager also issues every opaque operation identity.
func NewCandidateRuntime(
	ctx context.Context,
	cfg config.Config,
	pool *pgxpool.Pool,
	logger *slog.Logger,
	store cache.Store,
	environment string,
	destinations map[string]string,
	integrations credentials.Integrations,
) (*CandidateRuntime, error) {
`,
		)
	} else {
		source.WriteString(
			`func NewCandidateRuntime(
	cfg config.Config,
	pool *pgxpool.Pool,
	logger *slog.Logger,
	store cache.Store,
	environment string,
	destinations map[string]string,
) (*CandidateRuntime, error) {
`,
		)
	}

	source.WriteString(
		`
	if pool == nil || logger == nil || environment == "" {
		return nil, errors.New("invalid candidate runtime")
	}

	if store == nil {
		store = cache.Disabled{}
	}

	policy, err := access.NewPolicy()
	if err != nil {
		return nil, err
	}

	memberships := identity.NewMemberships(pool)
`,
	)

	if local {
		source.WriteString(
			`
	authentication, err := newCandidateAuthentication(
		ctx,
		cfg,
		pool,
		memberships,
		integrations,
	)
	if err != nil {
		return nil, err
	}
`,
		)
	} else {
		source.WriteString(
			`
	sessions, err := authpostgres.New(pool)
	if err != nil {
		return nil, err
	}

	authentication, err := transport.NewAuthentication(
		cfg.Auth,
		sessions,
		memberships,
	)
	if err != nil {
		return nil, err
	}
`,
		)
	}

	source.WriteString(
		`
	authorizer, err := access.NewAuthorizer(policy, memberships)
	if err != nil {
		return nil, err
	}

	_ = authorizer
	_ = destinations
	runtime := &CandidateRuntime{
		candidateRuntimeManager: authentication.Manager,
		candidateRuntimePool:    pool,
		candidateRuntimeLogger:  logger,
	}
`,
	)

	groups := candidateOperationGroups(m.Operations)

	source.WriteString(integrationSetup(m))

	if shared["adapters"] {
		source.WriteString("\n\tadapters := NewAuthoredAdapters(pool)\n")
	}

	if shared["machineVerifier"] {
		source.WriteString(
			"\n\tmachineVerifier := machineauth.NewVerifier(pool)\n",
		)
	}

	if federated {
		source.WriteString(
			`
	machineEnroller := machineauth.NewFederatedEnroller(pool, logger)
	runtime.candidateRuntimeFederation = machineEnroller
`,
		)
	} else if shared["machineEnroller"] {
		source.WriteString(
			"\n\tmachineEnroller := machineauth.NewEnroller(pool)\n",
		)
	}

	if shared["trustDB"] {
		source.WriteString("\n\ttrustDB := scope.NewDB(pool)\n")
	}

	if len(groups) > 0 {
		source.WriteString(
			`
	build := candidateBuild{
		runtime:        runtime,
		pool:           pool,
		store:          store,
		environment:    environment,
		destinations:   destinations,
		policy:         policy,
		authorizer:     authorizer,
		authentication: authentication,
		memberships:    memberships,
`,
		)

		for _, name := range candidateSharedNames {
			if shared[name] {
				fmt.Fprintf(&source, "\t\t%[1]s: %[1]s,\n", name)
			}
		}

		source.WriteString("\t}\n")
	}

	for _, group := range groups {
		fmt.Fprintf(
			&source,
			`
	if err := %s(build); err != nil {
		return nil, err
	}
`,
			candidateBuilderName(group),
		)
	}

	if err := writeAuthEvents(&source, m); err != nil {
		return nil, err
	}

	source.WriteString(
		`
	router := chi.NewRouter()
	router.Use(transport.SecurityHeaders)
	router.Use(transport.Recover(logger))

	evaluator := features.New(cfg.Features)

	reg := transport.Registrar{
		Router:   router,
		Auth:     authentication.Verifier,
		Sessions: authentication.HTTP,
		Features: evaluator,
		Logger:   logger,
		Policy:   policy,
` + integrationRegistrar(m) + `	}
`,
	)

	if m.hasIdempotentWrites() {
		source.WriteString(
			`
	idempotencyStore, err := idempostgres.New(pool)
	if err != nil {
		return nil, err
	}

	reg.Idempotency, err = transport.NewIdempotency(
		idempotencyStore,
		cfg.Server.BodyLimit,
	)
	if err != nil {
		return nil, err
	}
`,
		)
	}

	source.WriteString(
		`
	transport.RegisterSessions(reg, authentication)
`,
	)

	if local && m.AuthEventsOn() {
		source.WriteString(
			`	registerCandidateCredentials(router, authentication, events)
`,
		)
	} else if local {
		source.WriteString(
			`	registerCandidateCredentials(router, authentication)
`,
		)
	}

	source.WriteString(
		`	reg.Handle(
		paths.Health,
		func(w http.ResponseWriter, r *http.Request) {
			transport.JSON(w, 200, paths.HealthResponse{Data: "ok"})
		},
	)
`,
	)

	source.WriteString(
		`	// Only flags declared client-visible are listed, to authenticated
	// callers; a flag never grants authorization.
	reg.Handle(
		paths.GetFeatures,
		func(w http.ResponseWriter, r *http.Request) {
			transport.JSON(
				w,
				200,
				paths.FeaturesResponse{Data: evaluator.Visible()},
			)
		},
	)
`,
	)

	for _, group := range candidateEndpointGroups(m) {
		fmt.Fprintf(
			&source,
			`
	%s(
		reg,
		runtime,
		cfg.Server.BodyLimit,
	)
`,
			candidateRoutesName(group),
		)
	}

	source.WriteString(
		`
	_ = reg
	runtime.candidateRuntimeHandler = router

	return runtime, nil
}
`,
	)
	source.WriteString(`type CandidateWorkerCredentials struct {
`)

	for _, job := range m.Jobs {
		fmt.Fprintf(
			&source,
			`%s string
`,
			symbol(Endpoint{Group: job.Group, Action: job.Action}),
		)
	}

	for _, operation := range m.Operations {
		if operation.Scope == ScopeEachTenant {
			fmt.Fprintf(
				&source,
				`%s string
`,
				symbol(operation.Endpoint()),
			)
		}
	}

	source.WriteString(
		`}

func (r *CandidateRuntime) Worker(
	credentials CandidateWorkerCredentials,
) (*jobs.Worker, error) {
	if r == nil {
		return nil, errors.New("nil runtime")
	}

	handlers := map[jobs.Kind]jobs.Handler{}
	workerConfig := jobs.DefaultConfig()
`,
	)

	for _, group := range candidateHandlerGroups(m) {
		fmt.Fprintf(
			&source,
			`
	if err := %s(
		r,
		credentials,
		handlers,
	); err != nil {
		return nil, err
	}
`,
			candidateHandlersName(group),
		)
	}

	writeEachTenantHandlers(&source, m)

	if m.HasDeliveries() {
		source.WriteString(`
	if err := bindCandidateDeliveries(handlers); err != nil {
		return nil, err
	}
`)
	}

	source.WriteString(
		`
	store, err := jobspostgres.New(r.candidateRuntimePool)
	if err != nil {
		return nil, err
	}

	return jobs.NewWorker(store, handlers, workerConfig)
}
`,
	)

	writeEachTenantSchedule(&source, m)

	if len(authoredGroups) > 0 {
		source.WriteString(candidateTenantResourceSource)
	}

	if m.hasPathOperations() {
		source.WriteString(candidateTenantResourceIDSource)
	}

	// Keep imported candidate framework modules available for bootstrap
	// projects.
	source.WriteString(`var _ = identitygate.New
`)

	return candidateWithImports(m, source.Bytes())
}

// candidateTenantResourceIDSource is the policy of operations that bind path
// parameters: the resource key is the declared resource, a colon and the
// validated value of the one path parameter naming the record. The key is
// exactly that shape; a bare resource or an empty value is refused.
const candidateTenantResourceIDSource = `
func candidateTenantResourceID(resource string) rbac.ResourcePolicyFunc {
	return func(
		_ context.Context,
		request rbac.Request,
		id string,
	) error {
		prefix := resource + ":"
		if len(id) <= len(prefix) || id[:len(prefix)] != prefix ||
			request.Scope.TenantID == "" {
			return rbac.ErrForbidden
		}

		return nil
	}
}
`

// candidateTenantResourceSource is the tenant resource policy of authored
// operations: membership and permission are verified by the gate, row-level
// security isolates the data, and the resource must be the declared one.
const candidateTenantResourceSource = `
func candidateTenantResource(resource string) rbac.ResourcePolicyFunc {
	return func(
		_ context.Context,
		request rbac.Request,
		id string,
	) error {
		if id != resource || request.Scope.TenantID == "" {
			return rbac.ErrForbidden
		}

		return nil
	}
}
`
