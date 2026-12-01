package project

import (
	"bytes"
	"fmt"
)

// writeSystemOperation wires one provision or lookup operation: the shared
// attempt limiter plus either the provisioning gate over the declared ports
// or the generated lookup reader. Neither has a membership gate: no tenant
// or membership exists at that point.
func writeSystemOperation(
	source *bytes.Buffer,
	m Manifest,
	operation Operation,
	index int,
) error {
	attempts, window, err := ParseRateLimit(operation.RateLimit)
	if err != nil {
		return fmt.Errorf("operation %s: %w", operation.ID(), err)
	}

	suffix := fmt.Sprint(index)

	fmt.Fprintf(
		source,
		`
	limiter%[1]s, err := identity.NewAttemptLimiter(
		pool,
		%[2]d,
		time.Duration(%[3]d),
	)
	if err != nil {
		return nil, err
	}
`,
		suffix,
		attempts,
		window.Nanoseconds(),
	)

	if operation.Scope == ScopeEnroll {
		audit := ""

		if event, ok := m.AuthEventOperation(); ok {
			audit = fmt.Sprintf(
				`,
		func(ctx context.Context, verified machineports.Verified) error {
			return runtime.Operations.%[1]s.ExecuteMachine(
				ctx,
				verified,
				authEventModels.%[2]sRequest{Event: %[3]q},
			)
		}`,
				symbol(event.Endpoint()),
				event.Action,
				AuthEventMachineEnroll,
			)
		}

		fmt.Fprintf(
			source,
			`
	runtime.Operations.%[1]s = %[2]soperations.New%[3]s(
		machineEnroller,
		limiter%[4]s%[5]s,
	)
`,
			symbol(operation.Endpoint()),
			operation.Group,
			operation.Action,
			suffix,
			audit,
		)

		return nil
	}

	if operation.Scope == ScopeLookup {
		fmt.Fprintf(
			source,
			`
	runtime.Operations.%[1]s = %[2]soperations.New%[3]s(
		%[2]slookup.New%[3]sReader(pool),
		limiter%[4]s,
	)
`,
			symbol(operation.Endpoint()),
			operation.Group,
			operation.Action,
			suffix,
		)

		return nil
	}

	var ports bytes.Buffer

	transactional := false

	for _, id := range operation.Ports {
		if foreignPort(operation.Group, id) {
			transactional = true

			fmt.Fprintf(
				&ports,
				"\t\t\t%s: adapters.%sTx,\n",
				foreignPortField(id),
				adapterField(Port{ID: id}),
			)

			continue
		}

		fmt.Fprintf(
			&ports,
			"\t\t\t%s: adapters.%s,\n",
			modelName(id),
			adapterField(Port{ID: id}),
		)
	}

	if transactional {
		ports.WriteString("\t\t\tTxDB: adapters.DB,\n")
	}

	fmt.Fprintf(
		source,
		`
	runtime.Operations.%[1]s = %[2]soperations.New%[3]s(
		authentication.Manager,
		limiter%[4]s,
		%[2]slogic.%[3]sPorts{%[5]s},
	)
`,
		symbol(operation.Endpoint()),
		operation.Group,
		operation.Action,
		suffix,
		candidatePortLiteral(ports.String()),
	)

	return nil
}
