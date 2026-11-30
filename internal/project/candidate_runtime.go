package project

import (
	"bytes"
	"fmt"
	"go/format"
	"sort"
	"strconv"
)

func candidateRuntime(m Manifest) ([]byte, error) {
	var source bytes.Buffer

	q := strconv.Quote

	fmt.Fprintf(
		&source,
		`package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
"github.com/go-chi/chi/v5"
"github.com/jackc/pgx/v5/pgxpool"
auth "github.com/plutoframework/pluto-auth"
"github.com/plutoframework/pluto-core/cache"
identitygate "github.com/plutoframework/pluto-rbac/identity"
jobs "github.com/plutoframework/pluto-jobs"
jobspostgres "github.com/plutoframework/pluto-jobs/stores/postgres"
`,
	)

	if m.hasScope(ScopeProvision) || m.hasScope(ScopeLookup) ||
		m.hasScope(ScopeEnroll) || m.hasEachTenant() {
		source.WriteString("\t\"time\"\n")
	}

	if m.hasIdempotentWrites() {
		source.WriteString(
			"\tidempostgres \"github.com/plutoframework/pluto-core/stores/" +
				"postgres\"\n",
		)
	}

	if m.hasEachTenant() {
		source.WriteString("\t\"sync\"\n")
		fmt.Fprintf(
			&source,
			"\t\"%s/internal/storage/tenantindex\"\n",
			m.Project.Module,
		)
	}

	local := m.Capabilities.LocalCredentials
	internalImports := []string{
		"access",
		"config",
		"transport",
		"features",
		"storage/identity",
		"paths",
	}

	if local {
		internalImports = append(internalImports, "auth/credentials")
	} else {
		fmt.Fprintf(
			&source,
			`authpostgres "github.com/plutoframework/pluto-auth/stores/postgres"
`,
		)
	}

	if m.HasMachine() {
		internalImports = append(internalImports, "storage/machineauth")
	}

	if m.hasTrustOperations() {
		internalImports = append(internalImports, "scope")
	}

	if m.AuthEventsOn() && m.HasMachine() {
		fmt.Fprintf(
			&source,
			"\tmachineports %s\n",
			q(m.Project.Module+"/internal/ports/machineauth"),
		)
	}

	if m.AuthEventsOn() {
		operation, _ := m.Operation(m.Auth.Events.Operation)
		fmt.Fprintf(
			&source,
			"\tauthEventModels %s\n",
			q(m.Project.Module+"/internal/models/"+operation.Group),
		)
	}

	for _, name := range internalImports {
		fmt.Fprintf(&source, `	%s
`, q(m.Project.Module+"/internal/"+name))
	}

	groups := map[string]bool{}
	resources := map[string]ResourceContract{}
	contracts := map[string]OperationContract{}

	usedResources := map[string]bool{}
	for _, contract := range m.OperationContracts {
		usedResources[contract.Resource] = true
	}

	for _, resource := range m.Resources {
		resources[resource.ID()] = resource
		if usedResources[resource.ID()] {
			groups[resource.Group] = true
		}
	}

	sorted := []string{}
	for group := range groups {
		sorted = append(sorted, group)
	}

	sort.Strings(sorted)

	for _, group := range sorted {
		fmt.Fprintf(
			&source,
			`%sdomain %s
%sdata %s
`,
			group,
			q(m.Project.Module+"/internal/domain/"+group),
			group,
			q(m.Project.Module+"/internal/storage/"+group),
		)
	}

	opGroups := map[string]bool{}
	effectGroups := map[string]bool{}
	handlerGroups := map[string]bool{}
	jobGroups := map[string]bool{}

	for _, operation := range m.Operations {
		opGroups[operation.Group] = true
	}

	for _, contract := range m.OperationContracts {
		contracts[contract.ID] = contract
		if contract.Kind == "effect" {
			effectGroups[resources[contract.Resource].Group] = true
		}
	}

	for _, entry := range m.Endpoints {
		handlerGroups[entry.Group] = true
	}

	for _, job := range m.Jobs {
		jobGroups[job.Group] = true
	}

	for _, item := range []struct {
		set         map[string]bool
		alias, path string
	}{
		{opGroups, "operations", "operations"},
		{effectGroups, "effects", "infrastructure"},
		{handlerGroups, "handlers", "handlers"},
		{jobGroups, "jobs", "jobs"},
	} {
		names := []string{}
		for group := range item.set {
			names = append(names, group)
		}

		sort.Strings(names)

		for _, group := range names {
			fmt.Fprintf(
				&source,
				`%s%s %s
`,
				group,
				item.alias,
				q(m.Project.Module+"/internal/"+item.path+"/"+group),
			)
		}
	}

	authoredGroups := map[string]bool{}
	lookupGroups := map[string]bool{}

	for _, operation := range m.Operations {
		if operation.isAuthored() {
			authoredGroups[operation.Group] = true
		}

		if operation.Scope == ScopeLookup {
			lookupGroups[operation.Group] = true
		}
	}

	for group := range lookupGroups {
		fmt.Fprintf(
			&source,
			`%slookup %s
`,
			group,
			q(m.Project.Module+"/internal/storage/"+group),
		)
	}

	if len(authoredGroups) > 0 {
		source.WriteString(
			`rbac "github.com/plutoframework/pluto-rbac"
`,
		)

		names := []string{}
		for group := range authoredGroups {
			names = append(names, group)
		}

		sort.Strings(names)

		for _, group := range names {
			fmt.Fprintf(
				&source,
				`%slogic %s
`,
				group,
				q(m.Project.Module+"/internal/logic/"+group),
			)
		}
	}

	source.WriteString(`)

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

	if m.HasFederated() {
		source.WriteString(
			`	candidateRuntimeFederation *machineauth.FederatedEnroller
`,
		)
	}

	source.WriteString("}\n")

	if m.HasFederated() {
		source.WriteString(
			`
// Federation is the federated machine enroller, the composition seam for
// the key fetching client, the clock and an extra event observer.
func (r *CandidateRuntime) Federation() *machineauth.FederatedEnroller {
	return r.candidateRuntimeFederation
}

`,
		)
	}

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

	for _, resource := range m.Resources {
		if !usedResources[resource.ID()] {
			continue
		}

		fmt.Fprintf(
			&source,
			`
	machine%s, err := %sdomain.New%sMachine()
	if err != nil {
		return nil, err
	}
`,
			resource.Group+resource.Name,
			resource.Group,
			resource.Name,
		)
	}

	if len(authoredGroups) > 0 && len(m.Ports) > 0 {
		source.WriteString(
			`
	adapters := NewAuthoredAdapters(pool)
`,
		)
	}

	if m.hasTrustOperations() {
		source.WriteString(
			`
	trustDB := scope.NewDB(pool)
`,
		)
	}

	if m.HasMachine() && m.HasFederated() {
		source.WriteString(
			`
	machineVerifier := machineauth.NewVerifier(pool)
	machineEnroller := machineauth.NewFederatedEnroller(pool, logger)
	runtime.candidateRuntimeFederation = machineEnroller

	_, _ = machineVerifier, machineEnroller
`,
		)
	} else if m.HasMachine() {
		source.WriteString(
			`
	machineVerifier := machineauth.NewVerifier(pool)
	machineEnroller := machineauth.NewEnroller(pool)

	_, _ = machineVerifier, machineEnroller
`,
		)
	}

	for index, operation := range m.Operations {
		if operation.Scope == ScopeEachTenant {
			writeEachTenantOperation(&source, operation, index)

			continue
		}

		if operation.Scope != "" {
			if err := writeSystemOperation(
				&source,
				m,
				operation,
				index,
			); err != nil {
				return nil, err
			}

			continue
		}

		if operation.isMachine() {
			writeMachineOperation(&source, operation)

			continue
		}

		if operation.isAuthored() {
			writeAuthoredOperation(&source, operation, index)

			continue
		}

		contract := contracts[operation.ID()]
		resource := resources[contract.Resource]
		suffix := fmt.Sprint(index)
		fmt.Fprintf(
			&source,
			`
	policy%s, err := %sdata.New%sResourcePolicy(
		pool,
		%s,
	)
	if err != nil {
		return nil, err
	}

	requirement%s, err := authorizer.Require(%s)
	if err != nil {
		return nil, err
	}

	resource%s, err := requirement%s.WithResourcePolicy(
		policy%s,
	)
	if err != nil {
		return nil, err
	}

	gate%s, err := identitygate.New(
		authentication.Manager,
		resource%s,
		memberships,
	)
	if err != nil {
		return nil, err
	}
`,
			suffix,
			resource.Group,
			resource.Name,
			q(operation.ID()),
			suffix,
			q(operation.Permission),
			suffix,
			suffix,
			suffix,
			suffix,
			suffix,
		)

		if contract.Kind == "effect" {
			fmt.Fprintf(
				&source,
				`
	data%s, err := %seffects.New%sDelivery(
		pool,
		gate%s,
		destinations[%s],
	)
	if err != nil {
		return nil, err
	}
`,
				suffix,
				resource.Group,
				symbol(operation.Endpoint()),
				suffix,
				q(operation.ID()),
			)
		} else {
			fmt.Fprintf(
				&source,
				`
	data%s, err := %sdata.New%sData(
		pool,
		gate%s,
		machine%s,
		store,
		%s,
		environment,
		%s,
	)
	if err != nil {
		return nil, err
	}
`,
				suffix,
				resource.Group,
				resource.Name,
				suffix,
				resource.Group+resource.Name,
				q(m.Project.Name),
				q(operation.ID()),
			)
		}

		fmt.Fprintf(
			&source,
			`
	runtime.Operations.%s = %soperations.New%s(
		gate%s,
		machine%s,
		data%s,
	)
`,
			symbol(operation.Endpoint()),
			operation.Group,
			operation.Action,
			suffix,
			resource.Group+resource.Name,
			suffix,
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
	}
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

	for _, entry := range m.Endpoints {
		operation, _ := m.Operation(entry.Operation)
		fmt.Fprintf(
			&source,
			`
	%shandlers.Register%s(
		reg,
		runtime.Operations.%s,
		cfg.Server.BodyLimit,
	)
`,
			entry.Group,
			entry.Action,
			symbol(operation.Endpoint()),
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

	for index, job := range m.Jobs {
		operation, _ := m.Operation(job.Operation)
		fmt.Fprintf(
			&source,
			`
	handler%d, err := %sjobs.New%sHandler(
		r.Operations.%s,
		r.candidateRuntimeManager,
		credentials.%s,
	)
	if err != nil {
		return nil, err
	}

	handlers[%s] = handler%d
`,
			index,
			job.Group,
			job.Action,
			symbol(operation.Endpoint()),
			symbol(Endpoint{Group: job.Group, Action: job.Action}),
			q(job.Kind),
			index,
		)
	}

	source.WriteString(
		`
`,
	)

	writeEachTenantHandlers(&source, m)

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

	return format.Source(source.Bytes())
}

// writeAuthoredOperation wires one authored-body operation: its gate with the
// tenant resource policy, and the declared adapters as the logic ports. The
// gate is the only way the authored body runs.
func writeAuthoredOperation(
	source *bytes.Buffer,
	operation Operation,
	index int,
) {
	suffix := fmt.Sprint(index)

	policy := "candidateTenantResource"
	if len(operation.Path) != 0 {
		policy = "candidateTenantResourceID"
	}

	fmt.Fprintf(
		source,
		`
	requirement%[1]s, err := authorizer.Require(%[2]s)
	if err != nil {
		return nil, err
	}

	resource%[1]s, err := requirement%[1]s.WithResourcePolicy(
		%[4]s(%[3]s),
	)
	if err != nil {
		return nil, err
	}

	gate%[1]s, err := identitygate.New(
		authentication.Manager,
		resource%[1]s,
		memberships,
	)
	if err != nil {
		return nil, err
	}
`,
		suffix,
		strconv.Quote(operation.Permission),
		strconv.Quote(operation.Resource),
		policy,
	)

	var ports bytes.Buffer

	for _, id := range operation.Ports {
		if foreignPort(operation.Group, id) {
			fmt.Fprintf(
				&ports,
				"%s: adapters.%sTx, ",
				foreignPortField(id),
				adapterField(Port{ID: id}),
			)

			continue
		}

		fmt.Fprintf(
			&ports,
			"%s: adapters.%s, ",
			modelName(id),
			adapterField(Port{ID: id}),
		)
	}

	for _, id := range operation.Ports {
		if foreignPort(operation.Group, id) {
			ports.WriteString("TxDB: adapters.DB, ")

			break
		}
	}

	if operation.isTrust() {
		ports.WriteString("TxDB: trustDB, ")
	}

	fmt.Fprintf(
		source,
		`
	runtime.Operations.%[1]s = %[2]soperations.New%[3]s(
		gate%[4]s,
		%[2]slogic.%[3]sPorts{%[5]s},
	)
`,
		symbol(operation.Endpoint()),
		operation.Group,
		operation.Action,
		suffix,
		ports.String(),
	)
}

// writeMachineOperation wires one machine-authenticated operation: the
// signature verifier and the declared adapters as the logic ports. There is
// no user gate; the verifier is the only way the authored body runs.
func writeMachineOperation(source *bytes.Buffer, operation Operation) {
	var ports bytes.Buffer

	for _, id := range operation.Ports {
		if foreignPort(operation.Group, id) {
			fmt.Fprintf(
				&ports,
				"%s: adapters.%sTx, ",
				foreignPortField(id),
				adapterField(Port{ID: id}),
			)

			continue
		}

		fmt.Fprintf(
			&ports,
			"%s: adapters.%s, ",
			modelName(id),
			adapterField(Port{ID: id}),
		)
	}

	for _, id := range operation.Ports {
		if foreignPort(operation.Group, id) {
			ports.WriteString("TxDB: adapters.DB, ")

			break
		}
	}

	fmt.Fprintf(
		source,
		`
	runtime.Operations.%[1]s = %[2]soperations.New%[3]s(
		machineVerifier,
		%[2]slogic.%[3]sPorts{%[4]s},
	)
`,
		symbol(operation.Endpoint()),
		operation.Group,
		operation.Action,
		ports.String(),
	)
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
