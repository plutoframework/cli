package project

import (
	"fmt"
	"slices"
	"strings"
)

// Generated trust administration. A federated principal's trust entries are
// created, listed and deleted by three operations whose bodies, request and
// response handling are generated; the manifest declares only their
// metadata (gate, endpoint path and wire models), exactly like the enroll
// operation, so no authored code ever touches the trust table.
//
//	[[operations]]
//	group = "gateways"
//	action = "TrustCreate"
//	trust = "create"
//	principal = "gateways.Gateway"
//	permission = "gateways.manage"
//	resource = "gateways.trust"
//	resource_policy = "tenant"
//	body = "authored"
//	...
//
// The operation uses the ordinary protected authored-body gate, so identity,
// tenant membership and the declared admin permission are verified before
// the generated body runs. The generated body is the only code that may
// reach the trust methods of the transaction.

// Trust operation kinds.
const (
	TrustCreate = "create"
	TrustList   = "list"
	TrustDelete = "delete"
)

// trustKinds lists every kind a federated principal must declare once.
var trustKinds = []string{TrustCreate, TrustList, TrustDelete}

// trustShape is the exact wire models of one trust operation kind.
type trustShape struct {
	input  []string
	output []string
}

var trustShapes = map[string]trustShape{
	TrustCreate: {
		input: []string{
			"issuer:string",
			"audience:string",
			"subject:string",
			"role:string",
			"claims:json",
		},
		output: []string{
			"id:string",
			"issuer:string",
			"audience:string",
			"subject:string",
			"role:string",
			"claims:json",
		},
	},
	TrustList: {
		output: []string{"entries:json"},
	},
	TrustDelete: {
		input:  []string{"id:string"},
		output: []string{"id:string"},
	},
}

// isTrust reports a generated trust administration operation.
func (o Operation) isTrust() bool {
	return o.Trust != ""
}

// logicFile is the file declaring the Go body of an authored operation: an
// authored, create-once file, or the generated body of a trust operation.
func (o Operation) logicFile() string {
	name := rolesLogicDir + o.Group + "/" + lowerAction(o.Action)

	if o.isTrust() {
		return name + "_trust_gen.go"
	}

	return name + ".go"
}

// validateTrustOperation checks one operation with trust = "...".
func (o Operation) validateTrustOperation(
	m Manifest,
	models map[string]Model,
) error {
	shape, known := trustShapes[o.Trust]
	if !known {
		return fmt.Errorf("trust must be create, list or delete")
	}

	principal, ok := m.PrincipalByID(o.Principal)
	if !ok || !principal.IsFederated() || principal.Group() != o.Group {
		return fmt.Errorf(
			"principal %q must be a declared federated principal of "+
				"group %s",
			o.Principal,
			o.Group,
		)
	}

	if o.Body != BodyAuthored || o.Public || o.Scope != "" ||
		o.Auth != "" || len(o.Ports) != 0 || len(o.Query) != 0 ||
		len(o.Path) != 0 || o.Collection || o.RateLimit != "" ||
		o.Lookup != "" {
		return fmt.Errorf(
			"a trust operation requires body = \"authored\" (the " +
				"protected gate; the body itself is generated) and no " +
				"scope, auth, ports, query, path, collection or rate limit",
		)
	}

	federated := principal.Federated

	if o.Permission != federated.AdminPermission ||
		o.Resource != federated.AdminResource ||
		o.ResourcePolicy != "tenant" {
		return fmt.Errorf(
			"a trust operation requires permission = %q, resource = %q "+
				"and resource_policy = \"tenant\"",
			federated.AdminPermission,
			federated.AdminResource,
		)
	}

	if err := o.checkTrustWrite(); err != nil {
		return err
	}

	if o.Response != ResponseObject || o.Output == "" {
		return fmt.Errorf("a trust operation requires response = \"object\"")
	}

	return o.checkTrustModels(shape, models)
}

// checkTrustWrite requires create and delete to be non-replayable writes
// and list to be a plain read.
func (o Operation) checkTrustWrite() error {
	if o.Trust == TrustList {
		if o.Write || o.Idempotency != "none" {
			return fmt.Errorf(
				"trust = \"list\" requires a read with idempotency = " +
					"\"none\"",
			)
		}

		return nil
	}

	if !o.Write || o.Idempotency != "exempt" ||
		strings.TrimSpace(o.ReplayReason) == "" {
		return fmt.Errorf(
			"trust = %q requires a write with idempotency = \"exempt\" "+
				"and a replay_reason",
			o.Trust,
		)
	}

	return nil
}

func (o Operation) checkTrustModels(
	shape trustShape,
	models map[string]Model,
) error {
	if (o.Input != "") != (shape.input != nil) {
		return fmt.Errorf(
			"trust = %q input model must be %s",
			o.Trust,
			describeFields(shape.input),
		)
	}

	for ref, want := range map[string][]string{
		o.Input:  shape.input,
		o.Output: shape.output,
	} {
		if ref == "" {
			continue
		}

		model, ok := models[ref]
		if !ok {
			return fmt.Errorf("references undeclared model %s", ref)
		}

		if !slices.Equal(model.Fields, want) {
			return fmt.Errorf(
				"model %s must have exactly the fields %v",
				ref,
				want,
			)
		}
	}

	return nil
}

func describeFields(fields []string) string {
	if fields == nil {
		return "absent"
	}

	return fmt.Sprint(fields)
}

// validateTrustOperations requires each federated principal to declare
// every trust operation exactly once, and nothing else on its admin
// resource: the generated transaction trust methods are usable only inside
// an operation on that resource, so only generated bodies may live there.
func validateTrustOperations(m Manifest) error {
	for _, principal := range m.Principals {
		if !principal.IsFederated() {
			continue
		}

		counts := map[string]int{}

		for _, operation := range m.Operations {
			if operation.isTrust() && operation.Principal == principal.ID {
				counts[operation.Trust]++
			}
		}

		for _, kind := range trustKinds {
			if counts[kind] != 1 {
				return fmt.Errorf(
					"principal %s declares federated enrollment and "+
						"requires exactly one operation with trust = %q "+
						"to administer its trust entries",
					principal.ID,
					kind,
				)
			}
		}
	}

	return nil
}

// hasTrustOperations reports generated trust administration, whose bodies
// open their transaction through a scoped DB built by the runtime factory.
func (m Manifest) hasTrustOperations() bool {
	for _, operation := range m.Operations {
		if operation.isTrust() {
			return true
		}
	}

	return false
}
