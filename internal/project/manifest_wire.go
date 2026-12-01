package project

import (
	"fmt"
)

// Custom wire profile. By default an authored operation's HTTP response is a
// generated JSON envelope: {"data": ...} on success and {"error": {...}} on
// failure. A protocol such as SCIM fixes its own bodies, status codes and
// Content-Type, so an operation can opt out of the envelopes:
//
//	wire = "custom"
//
// The authored body then receives the request as bytes and returns the whole
// response (status, Content-Type, headers and body), and the generated handler
// writes exactly that. Everything that decides whether the body may run is
// unchanged and generated: the route gate (session or integration token), the
// tenant binding, the permission and the resource policy. A rejection there
// never reaches authored code and keeps the default error envelope.

const (
	// WireCustom hands status, Content-Type and body to authored code.
	WireCustom = "custom"

	// maxWireHeaders bounds the extra headers a custom response may set.
	maxWireHeaders = 8
)

// isWire reports an operation whose HTTP response is authored.
func (o Operation) isWire() bool {
	return o.Wire == WireCustom
}

// hasWire reports whether any operation uses the custom wire profile.
func (m Manifest) hasWire() bool {
	for _, operation := range m.Operations {
		if operation.isWire() {
			return true
		}
	}

	return false
}

// HasWire tells templates to render the custom wire runtime.
func (d templateData) HasWire() bool {
	return d.Manifest.hasWire()
}

// validateWire checks the wire option of one operation. Without it, nothing
// is required of the operation here.
func (o Operation) validateWire(m Manifest) error {
	switch o.Wire {
	case "":
		return nil
	case WireCustom:
	default:
		return fmt.Errorf("wire must be %q or omitted", WireCustom)
	}

	if o.Body != BodyAuthored || o.Public || o.Scope != "" ||
		o.Lookup != "" || o.RateLimit != "" || o.Principal != "" ||
		o.Trust != "" || o.Schedule != "" || o.ServiceRole != "" ||
		o.isMachine() || o.isStream() {
		return fmt.Errorf(
			"wire = \"custom\" requires body = \"authored\" and a " +
				"protected operation without a system scope, machine " +
				"authentication or a stream",
		)
	}

	if o.Response != "" || o.Input != "" || o.Output != "" ||
		o.Item != "" || len(o.Query) != 0 || len(o.Path) != 0 ||
		o.Collection {
		return fmt.Errorf(
			"wire = \"custom\" replaces the generated request and " +
				"response models: omit response, input, output, item, " +
				"query, path and collection; the body reads the raw " +
				"request and returns the whole response",
		)
	}

	if o.Write && o.Idempotency != "exempt" {
		return fmt.Errorf(
			"wire = \"custom\" writes use idempotency = \"exempt\" with a " +
				"replay_reason: the generated replay store only keeps " +
				"default envelopes",
		)
	}

	return o.validateWireEndpoints(m)
}

// validateWireEndpoints requires exactly one HTTP entry whose method matches
// the operation, and none of the typed bindings a default entry takes.
func (o Operation) validateWireEndpoints(m Manifest) error {
	count := 0

	for _, entry := range m.Endpoints {
		if entry.Operation != o.ID() {
			continue
		}

		count++

		if entry.Transport != "" || len(entry.Origins) != 0 {
			return fmt.Errorf(
				"wire = \"custom\" cannot be exposed as a stream",
			)
		}

		if entry.ResourceSource != "" {
			return fmt.Errorf(
				"wire = \"custom\" endpoints take no resource_source; the " +
					"gate is bound to the operation's fixed resource",
			)
		}

		if o.Write != entry.isWrite() {
			return fmt.Errorf(
				"wire = \"custom\" endpoint method %s does not match "+
					"write = %t",
				entry.Method,
				o.Write,
			)
		}

		if entry.Method != "GET" && !o.Write {
			return fmt.Errorf(
				"a read operation with wire = \"custom\" uses GET",
			)
		}
	}

	if count != 1 {
		return fmt.Errorf(
			"wire = \"custom\" requires exactly one HTTP endpoint, found %d",
			count,
		)
	}

	for _, job := range m.Jobs {
		if job.Operation == o.ID() {
			return fmt.Errorf(
				"wire = \"custom\" cannot be run by job %s.%s",
				job.Group,
				job.Action,
			)
		}
	}

	for _, agent := range m.Agents {
		if agent.Operation == o.ID() {
			return fmt.Errorf(
				"wire = \"custom\" cannot be offered to agent %s.%s",
				agent.Group,
				agent.Action,
			)
		}
	}

	return nil
}
