package project

import (
	"bytes"
	"fmt"
	"strconv"
	"time"
)

// writeEachTenantOperation wires one tenant job: a service authorizer whose
// only role is the declared service role, the gate over the generated tenant
// index and the job queue. The authorizer is used by this gate alone, whose
// identity can only come from the configured service credential.
func writeEachTenantOperation(
	source *bytes.Buffer,
	operation Operation,
	index int,
) {
	suffix := fmt.Sprint(index)

	var ports bytes.Buffer

	for _, id := range operation.Ports {
		fmt.Fprintf(
			&ports,
			"\t\t\t%s: adapters.%s,\n",
			modelName(id),
			adapterField(Port{ID: id}),
		)
	}

	fmt.Fprintf(
		source,
		`
	serviceAuthorizer%[1]s, err := rbac.NewAuthorizer(
		policy,
		rbac.RoleResolverFunc(
			func(
				context.Context,
				string,
				rbac.Scope,
			) ([]rbac.RoleID, error) {
				return []rbac.RoleID{rbac.RoleID(%[2]s)}, nil
			}),
		rbac.Options{RequireTenant: true})
	if err != nil {
		return nil, err
	}

	requirement%[1]s, err := serviceAuthorizer%[1]s.Require(%[3]s)
	if err != nil {
		return nil, err
	}

	resource%[1]s, err := requirement%[1]s.WithResourcePolicy(
		candidateTenantResource(%[4]s),
	)
	if err != nil {
		return nil, err
	}

	tenants%[1]s := tenantindex.New(pool)

	gate%[1]s, err := identitygate.New(
		authentication.Manager,
		resource%[1]s,
		tenants%[1]s,
	)
	if err != nil {
		return nil, err
	}

	queue%[1]s, err := tenantindex.NewQueue(pool)
	if err != nil {
		return nil, err
	}

	runtime.Operations.%[5]s = %[6]soperations.New%[7]s(
		gate%[1]s,
		authentication.Manager,
		tenants%[1]s,
		queue%[1]s,
		%[6]slogic.%[7]sPorts{%[8]s},
	)
`,
		suffix,
		strconv.Quote(operation.ServiceRole),
		strconv.Quote(operation.Permission),
		strconv.Quote(operation.Resource),
		symbol(operation.Endpoint()),
		operation.Group,
		operation.Action,
		candidatePortLiteral(ports.String()),
	)
}

// writeEachTenantHandlers sizes the worker for the slowest declared tenant
// timeout. The handlers themselves are bound by the group shards.
func writeEachTenantHandlers(source *bytes.Buffer, m Manifest) {
	longest := defaultTenantJobTimeout

	for _, operation := range m.Operations {
		if operation.Scope != ScopeEachTenant {
			continue
		}

		if timeout := operation.TenantTimeout(); timeout > longest {
			longest = timeout
		}
	}

	if longest > defaultTenantJobTimeout {
		fmt.Fprintf(
			source,
			`
	workerConfig.HandlerTimeout = time.Duration(%d)
	workerConfig.LeaseDuration = workerConfig.HandlerTimeout + time.Minute
`,
			int64(longest),
		)
	}
}

// writeEachTenantGroupHandlers binds the tenant job delivery handlers of one
// group into the worker's handler map.
func writeEachTenantGroupHandlers(
	source *bytes.Buffer,
	m Manifest,
	group string,
) {
	for _, operation := range m.Operations {
		if operation.Scope != ScopeEachTenant || operation.Group != group {
			continue
		}

		fmt.Fprintf(
			source,
			`
	tenantJob%[1]s, err := r.Operations.%[1]s.Handler(workerCredentials.%[1]s)
	if err != nil {
		return err
	}

	handlers[%[2]soperations.%[3]sKind] = tenantJob%[1]s
`,
			symbol(operation.Endpoint()),
			operation.Group,
			operation.Action,
		)
	}
}

// candidateScheduledGroups lists the groups with a scheduled tenant job.
func candidateScheduledGroups(m Manifest) []string {
	scheduled := []Operation{}

	for _, operation := range m.Operations {
		if operation.Scope == ScopeEachTenant &&
			operation.Interval() != time.Duration(0) {
			scheduled = append(scheduled, operation)
		}
	}

	return candidateOperationGroups(scheduled)
}

// writeEachTenantGroupSchedule renders the scheduler loops of one group: one
// per scheduled tenant job.
func writeEachTenantGroupSchedule(
	source *bytes.Buffer,
	m Manifest,
	group string,
) {
	for _, operation := range m.Operations {
		if operation.Scope != ScopeEachTenant ||
			operation.Group != group ||
			operation.Interval() == time.Duration(0) {
			continue
		}

		fmt.Fprintf(
			source,
			`
	loops.Add(1)

	go func() {
		defer loops.Done()

		r.scheduleEvery(
			ctx,
			%[1]soperations.%[2]sInterval,
			%[3]s,
			r.Operations.%[4]s.Enqueue,
		)
	}()
`,
			operation.Group,
			operation.Action,
			strconv.Quote(operation.ID()),
			symbol(operation.Endpoint()),
		)
	}
}

// writeEachTenantSchedule renders the scheduler: one loop per scheduled tenant
// job, each tick enumerating tenants through the generated index.
func writeEachTenantSchedule(source *bytes.Buffer, m Manifest) {
	if !m.hasEachTenant() {
		return
	}

	source.WriteString(`
// Schedule runs the tenant job schedulers until ctx ends. A job with
// schedule = "triggered" has no loop; call its Enqueue on the runtime's
// operations instead.
func (r *CandidateRuntime) Schedule(ctx context.Context) error {
	if r == nil {
		return errors.New("nil runtime")
	}

	var loops sync.WaitGroup
`)

	for _, group := range candidateScheduledGroups(m) {
		fmt.Fprintf(
			source,
			`
	%s(ctx, r, &loops)
`,
			candidateScheduleName(group),
		)
	}

	source.WriteString(`
	loops.Wait()

	return ctx.Err()
}

// scheduleEvery runs one tick immediately and then every interval. A failed
// tick is logged without its error text, which can carry data, and retried on
// the next tick.
func (r *CandidateRuntime) scheduleEvery(
	ctx context.Context,
	interval time.Duration,
	id string,
	tick func(context.Context) error,
) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if err := tick(ctx); err != nil && ctx.Err() == nil {
			r.candidateRuntimeLogger.Error(
				"tenant job enqueue failed",
				"job", id)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
`)
}
