package project

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Integration principals. A service caller (a SCIM client, a provisioning
// webhook, a partner system) is neither a user nor an enrolled machine: it
// holds a long-lived bearer token that an operator issued for one tenant. A
// declared integration binds that token kind to one declared role.
//
//   - [[integrations]] names the principal and the service role it is mapped
//     to. The name is the principal label stored with every token; a token
//     issued under another label never authenticates here.
//   - auth = "integration:<name>" on an operation, or groups = [...] on the
//     integration, marks routes whose only authentication is that token.
//
// The token proves a live credential and its tenant only. Authority is the
// mapped role's permissions, checked by the same RBAC gate as any request.

const (

	// integrationAuthPrefix marks an operation authenticated only by an
	// integration token: no user session, no membership lookup.
	integrationAuthPrefix = "integration:"

	maxIntegrations = 16
)

var integrationName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// Integration declares one tenant-scoped service principal.
type Integration struct {

	// Name is the principal label stored with each issued token.
	Name string `toml:"name"`

	// Role is the declared [[roles]] id whose permissions the principal is
	// granted. The role is never assigned to a user by this declaration.
	Role string `toml:"role"`

	// Groups optionally marks every operation of these groups as using this
	// principal. An operation may instead name it with auth =
	// "integration:<name>".
	Groups []string `toml:"groups,omitempty"`
}

// IntegrationName returns the integration an operation names with auth =
// "integration:<name>", or empty.
func (o Operation) IntegrationName() string {
	name, found := strings.CutPrefix(o.Auth, integrationAuthPrefix)
	if !found {
		return ""
	}

	return name
}

// isIntegration reports an operation authenticated by an integration token.
func (o Operation) isIntegration() bool {
	return strings.HasPrefix(o.Auth, integrationAuthPrefix)
}

// HasIntegration tells templates to render integration-token support.
func (m Manifest) HasIntegration() bool {
	return len(m.Integrations) != 0
}

// HasIntegration tells templates to render integration-token support.
func (d templateData) HasIntegration() bool {
	return d.Manifest.HasIntegration()
}

// IntegrationByName returns the declared integration.
func (m Manifest) IntegrationByName(name string) (Integration, bool) {
	for _, integration := range m.Integrations {
		if integration.Name == name {
			return integration, true
		}
	}

	return Integration{}, false
}

// ApplyIntegrationGroups copies a group-level declaration onto the operations
// of each listed group, so every later stage sees one explicit auth value per
// operation. An operation that already names another authentication is a
// conflict, never silently overridden.
func (m *Manifest) ApplyIntegrationGroups() error {
	owners := map[string]string{}

	for _, integration := range m.Integrations {
		for _, group := range integration.Groups {
			if prior, taken := owners[group]; taken &&
				prior != integration.Name {
				return fmt.Errorf(
					"group %s is claimed by integrations %s and %s",
					group,
					prior,
					integration.Name,
				)
			}

			owners[group] = integration.Name
		}
	}

	for index, operation := range m.Operations {
		name, claimed := owners[operation.Group]
		if !claimed {
			continue
		}

		want := integrationAuthPrefix + name

		switch operation.Auth {
		case "":
			m.Operations[index].Auth = want
		case want:
		default:
			return fmt.Errorf(
				"operation %s uses auth %q but group %s is marked for "+
					"integration %s",
				operation.ID(),
				operation.Auth,
				operation.Group,
				name,
			)
		}
	}

	return nil
}

// validateIntegrations checks the declarations and every operation that uses
// one. It runs inside the candidate seam validation, so published projects
// cannot declare an integration at all.
func validateIntegrations(m Manifest) error {
	if !m.HasIntegration() {
		for _, operation := range m.Operations {
			if operation.isIntegration() {
				return fmt.Errorf(
					"operation %s requires a declared [[integrations]] "+
						"entry",
					operation.ID(),
				)
			}
		}

		return nil
	}

	if len(m.Integrations) > maxIntegrations {
		return fmt.Errorf(
			"at most %d integrations may be declared",
			maxIntegrations,
		)
	}

	if m.Capabilities.Tenancy != "multi" {
		return fmt.Errorf(
			"integrations are tenant-scoped and require tenancy = \"multi\"",
		)
	}

	seen := map[string]bool{}

	for _, integration := range m.Integrations {
		if err := integration.validate(m); err != nil {
			return fmt.Errorf("integration %s: %w", integration.Name, err)
		}

		if seen[integration.Name] {
			return fmt.Errorf("duplicate integration %s", integration.Name)
		}

		seen[integration.Name] = true
	}

	for _, integration := range m.Integrations {
		if m.integrationUses(integration.Name) == 0 {
			return fmt.Errorf(
				"integration %s is not used by any operation; declare "+
					"auth = \"integration:%s\" or groups",
				integration.Name,
				integration.Name,
			)
		}
	}

	return validateIntegrationEndpoints(m)
}

func (i Integration) validate(m Manifest) error {
	if !integrationName.MatchString(i.Name) {
		return fmt.Errorf(
			"name must be lowercase letters, digits and underscores",
		)
	}

	role, ok := m.roleByID(i.Role)
	if !ok {
		return fmt.Errorf("role %q is not a declared [[roles]] entry", i.Role)
	}

	if len(role.Permissions) == 0 {
		return fmt.Errorf(
			"role %s grants no permission directly; a service role must "+
				"list the permissions its operations require",
			i.Role,
		)
	}

	seen := map[string]bool{}

	for _, group := range i.Groups {
		if !packageName.MatchString(group) {
			return fmt.Errorf("group %q is not a valid group name", group)
		}

		if seen[group] {
			return fmt.Errorf("group %s is listed twice", group)
		}

		seen[group] = true

		used := false

		for _, operation := range m.Operations {
			used = used || operation.Group == group
		}

		if !used {
			return fmt.Errorf("group %s has no operations", group)
		}
	}

	return nil
}

func (m Manifest) roleByID(id string) (RoleContract, bool) {
	for _, role := range m.Roles {
		if role.ID == id {
			return role, true
		}
	}

	return RoleContract{}, false
}

func (m Manifest) integrationUses(name string) int {
	count := 0

	for _, operation := range m.Operations {
		if operation.IntegrationName() == name {
			count++
		}
	}

	return count
}

// validateIntegrationOperation checks one auth = "integration:<name>"
// operation: an authored, protected, tenant-bound body whose permission the
// mapped role grants directly.
func (o Operation) validateIntegrationOperation(
	m Manifest,
	ports map[string]Port,
	models map[string]Model,
) error {
	integration, ok := m.IntegrationByName(o.IntegrationName())
	if !ok {
		return fmt.Errorf(
			"auth %q names an undeclared integration",
			o.Auth,
		)
	}

	if o.Body != BodyAuthored || o.Public || o.Scope != "" ||
		o.Lookup != "" || o.RateLimit != "" || o.Principal != "" ||
		o.Trust != "" || o.Schedule != "" || o.ServiceRole != "" {
		return fmt.Errorf(
			"an integration operation requires body = \"authored\" and a " +
				"protected operation without a system scope",
		)
	}

	if o.Permission == "" {
		return fmt.Errorf(
			"an integration operation requires a permission granted by "+
				"role %s",
			integration.Role,
		)
	}

	role, _ := m.roleByID(integration.Role)
	if !slices.Contains(role.Permissions, o.Permission) {
		return fmt.Errorf(
			"permission %q is not granted directly by role %s of "+
				"integration %s",
			o.Permission,
			role.ID,
			integration.Name,
		)
	}

	if o.Resource == "" || o.ResourcePolicy != "tenant" {
		return fmt.Errorf(
			"an integration operation requires resource and " +
				"resource_policy = \"tenant\"",
		)
	}

	if err := o.validateIntegrationShape(); err != nil {
		return err
	}

	for _, id := range o.Ports {
		if _, ok := ports[id]; !ok {
			return fmt.Errorf("references undeclared port %s", id)
		}

		if err := o.checkPortGroup(ports[id]); err != nil {
			return err
		}
	}

	if err := o.validateResource(); err != nil {
		return err
	}

	if err := o.validateModelRefs(models); err != nil {
		return err
	}

	return o.validateQuery()
}

// validateIntegrationShape limits an integration operation to the shapes its
// generated gate serves: one object (read or write) or a custom wire.
func (o Operation) validateIntegrationShape() error {
	if o.isWire() {
		return nil
	}

	if o.Response != ResponseObject || o.Output == "" || o.Item != "" ||
		o.Collection {
		return fmt.Errorf(
			"an integration operation requires response = \"object\" with " +
				"an output model, or wire = \"custom\"",
		)
	}

	if o.Write && o.Idempotency != "exempt" {
		return fmt.Errorf(
			"an integration write uses idempotency = \"exempt\" with a " +
				"replay_reason: the generated replay claim is bound to a " +
				"user session",
		)
	}

	if o.Write && (o.Input == "" || len(o.Query) != 0) ||
		!o.Write && o.Input != "" {
		return fmt.Errorf(
			"an integration write takes a JSON input model; an " +
				"integration read takes declared query parameters and no " +
				"input",
		)
	}

	if len(o.Path) != 0 {
		return fmt.Errorf(
			"typed path parameters are not supported on integration " +
				"operations; use wire = \"custom\" to read path segments",
		)
	}

	return nil
}

// validateIntegrationEndpoints requires every integration operation to be
// exposed by exactly one endpoint. A default-wire operation fixes the method
// by its write flag; a custom wire chooses its own.
func validateIntegrationEndpoints(m Manifest) error {
	for _, operation := range m.Operations {
		if !operation.isIntegration() {
			continue
		}

		count := 0

		for _, endpoint := range m.Endpoints {
			if endpoint.Operation != operation.ID() {
				continue
			}

			count++

			if endpoint.Transport != "" || len(endpoint.Origins) != 0 {
				return fmt.Errorf(
					"operation %s: an integration route cannot be a stream",
					operation.ID(),
				)
			}

			if operation.isWire() {
				continue
			}

			if len(pathSegments(endpoint.Path)) != 0 {
				return fmt.Errorf(
					"operation %s: {segments} in the path need "+
						"wire = \"custom\"",
					operation.ID(),
				)
			}

			method := "GET"
			if operation.Write {
				method = "POST"
			}

			if endpoint.Method != method {
				return fmt.Errorf(
					"operation %s endpoint must use %s",
					operation.ID(),
					method,
				)
			}
		}

		if count != 1 {
			return fmt.Errorf(
				"operation %s requires exactly one endpoint",
				operation.ID(),
			)
		}

		if err := operation.rejectBackgroundUse(m); err != nil {
			return err
		}
	}

	return nil
}

// rejectBackgroundUse keeps an integration operation off jobs and agent
// tools: its generated gate takes a service caller, which neither supplies.
func (o Operation) rejectBackgroundUse(m Manifest) error {
	for _, job := range m.Jobs {
		if job.Operation == o.ID() {
			return fmt.Errorf(
				"operation %s: an integration operation cannot be run by "+
					"job %s.%s",
				o.ID(),
				job.Group,
				job.Action,
			)
		}
	}

	for _, agent := range m.Agents {
		if agent.Operation == o.ID() {
			return fmt.Errorf(
				"operation %s: an integration operation cannot be offered "+
					"to agent %s.%s",
				o.ID(),
				agent.Group,
				agent.Action,
			)
		}
	}

	return nil
}
