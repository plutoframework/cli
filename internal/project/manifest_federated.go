package project

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Federated enrollment. A machine principal may declare that a workload can
// enroll by presenting an external OIDC token instead of a host-issued
// single-use token. The workload still presents its own ed25519 public key
// and the result is the same ed25519-bound machine enrollment; no new
// credential type exists.
//
//	[[principals]]
//	id = "gateways.Gateway"
//	...
//	[principals.federated]
//	audience = "https://gateways.example.com"
//	issuers = ["https://token.actions.githubusercontent.com"]
//	roles = ["gateway"]
//	role_column = "role"
//	admin_permission = "gateways.manage"
//	admin_resource = "gateways.trust"
//
// The declaration is the policy envelope. The concrete trust entries (issuer,
// audience, subject and claim rules, role) are per-tenant rows of a generated
// forced-RLS table, created, listed and deleted by three generated
// operations (trust = "create", "list", "delete"; see
// manifest_federated_trust.go). They sit behind the declared admin
// permission on the declared admin resource, and the generated Tx methods
// work only inside an operation on that resource, which validation reserves
// for those operations, so trust administration cannot be exposed under a
// weaker gate.

const (
	maxFederatedRoles   = 16
	maxFederatedIssuers = 16
	maxFederatedText    = 255
	maxFederatedIssuer  = 512
)

// Federated is the optional federated enrollment declaration of a principal.
type Federated struct {

	// Audience is the default audience of a trust entry that names none. A
	// token must carry the audience of the trust entry that admits it.
	Audience string `toml:"audience"`

	// Issuers optionally restricts the issuers a tenant may trust. Empty
	// admits any https issuer.
	Issuers []string `toml:"issuers,omitempty"`

	// Roles are the roles a trust entry may assign; each is a declared role.
	Roles []string `toml:"roles"`

	// RoleColumn is the machine table column that receives the role of the
	// trust entry that admitted the machine. Only generated code writes it.
	RoleColumn string `toml:"role_column"`

	// AdminPermission is the user permission that gates trust
	// administration. A declared role must grant it.
	AdminPermission string `toml:"admin_permission"`

	// AdminResource is the gate resource of the operations that create, list
	// and delete trust entries. The generated Tx methods refuse any other
	// resource; every operation on it must require AdminPermission.
	AdminResource string `toml:"admin_resource"`
}

// IsFederated reports a principal that accepts federated enrollment.
func (p Principal) IsFederated() bool {
	return p.Federated != nil
}

// HasFederated tells templates to render federated enrollment.
func (m Manifest) HasFederated() bool {
	for _, principal := range m.Principals {
		if principal.IsFederated() {
			return true
		}
	}

	return false
}

// HasFederated tells templates to render federated enrollment.
func (d templateData) HasFederated() bool {
	return d.Manifest.HasFederated()
}

// validateIssuerURL requires an absolute https issuer without credentials,
// query or fragment.
func validateIssuerURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || len(raw) > maxFederatedIssuer ||
		parsed.Scheme != "https" || parsed.Host == "" ||
		parsed.Hostname() == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" ||
		strings.ContainsAny(raw, " \t\r\n") {
		return fmt.Errorf(
			"issuer %q must be an absolute https URL without credentials, "+
				"query or fragment",
			raw,
		)
	}

	return nil
}

func (p Principal) validateFederated(m Manifest, table Table) error {
	federated := p.Federated
	if federated == nil {
		return nil
	}

	if m.Capabilities.Tenancy != "multi" || table.TenantColumn == "" {
		return fmt.Errorf(
			"federated enrollment requires a tenant-scoped principal: " +
				"multi tenancy and a table with a tenant column",
		)
	}

	audience := strings.TrimSpace(federated.Audience)
	if audience == "" || audience != federated.Audience ||
		len(audience) > maxFederatedText ||
		strings.ContainsAny(audience, " \t\r\n") {
		return fmt.Errorf(
			"federated audience is required: 1 to %d characters, no "+
				"whitespace",
			maxFederatedText,
		)
	}

	if err := federated.validateIssuers(); err != nil {
		return err
	}

	if err := federated.validateRoles(m); err != nil {
		return err
	}

	if err := federated.validateAdmin(m); err != nil {
		return err
	}

	return p.validateRoleColumn(table)
}

// validateAdmin checks the gate of trust administration: the permission is a
// real user permission some role grants, and the resource is a plain
// dotted id that is not a resource of another feature.
func (f Federated) validateAdmin(m Manifest) error {
	granted := false

	for _, role := range m.Roles {
		if slices.Contains(role.Permissions, f.AdminPermission) {
			granted = true
		}
	}

	if f.AdminPermission == "" || !granted {
		return fmt.Errorf(
			"federated admin_permission %q must be a permission granted by "+
				"a declared role",
			f.AdminPermission,
		)
	}

	if !machinePermission.MatchString(f.AdminResource) {
		return fmt.Errorf(
			"federated admin_resource %q must be a dotted lowercase id",
			f.AdminResource,
		)
	}

	return nil
}

func (f Federated) validateIssuers() error {
	if len(f.Issuers) > maxFederatedIssuers {
		return fmt.Errorf(
			"federated issuers allows at most %d entries",
			maxFederatedIssuers,
		)
	}

	seen := map[string]bool{}

	for _, issuer := range f.Issuers {
		if err := validateIssuerURL(issuer); err != nil {
			return fmt.Errorf("federated %w", err)
		}

		if seen[issuer] {
			return fmt.Errorf("federated issuer %q is repeated", issuer)
		}

		seen[issuer] = true
	}

	return nil
}

func (f Federated) validateRoles(m Manifest) error {
	if len(f.Roles) == 0 || len(f.Roles) > maxFederatedRoles {
		return fmt.Errorf(
			"federated roles requires 1 to %d declared roles",
			maxFederatedRoles,
		)
	}

	declared := map[string]bool{}
	for _, role := range m.Roles {
		declared[role.ID] = true
	}

	seen := map[string]bool{}

	for _, role := range f.Roles {
		if !declared[role] {
			return fmt.Errorf(
				"federated role %q is unknown: it must be a declared role",
				role,
			)
		}

		if seen[role] {
			return fmt.Errorf("federated role %q is repeated", role)
		}

		seen[role] = true
	}

	return nil
}

func (p Principal) validateRoleColumn(table Table) error {
	column := p.Federated.RoleColumn

	if !snakeName.MatchString(column) {
		return fmt.Errorf(
			"federated role_column must be a snake_case column of the " +
				"principal table",
		)
	}

	if slices.Contains(
		[]string{
			table.TenantColumn,
			p.IDColumn,
			p.KeyColumn,
			p.StateColumn,
		},
		column,
	) {
		return fmt.Errorf(
			"federated role_column must differ from the tenant, id, key " +
				"and state columns",
		)
	}

	return nil
}

// validateFederatedEnrollment requires an enroll operation for every
// federated principal. The shared validation only knows principals in
// general; a federated one is named so the error points at the declaration.
func validateFederatedEnrollment(m Manifest, enrolled map[string]string) error {
	for _, principal := range m.Principals {
		if principal.IsFederated() && enrolled[principal.ID] == "" {
			return fmt.Errorf(
				"principal %s declares federated enrollment but has no "+
					"scope = \"enroll\" operation to serve it",
				principal.ID,
			)
		}
	}

	if err := validateTrustOperations(m); err != nil {
		return err
	}

	return validateTrustAdministration(m)
}

// validateTrustAdministration requires every operation on a federated
// principal's admin resource to be an ordinary protected user operation
// gated by the declared admin permission. The generated Tx trust methods are
// usable only on that resource, so this is what makes the admin permission
// the gate of trust administration.
func validateTrustAdministration(m Manifest) error {
	resources := map[string]string{}

	for _, principal := range m.Principals {
		if !principal.IsFederated() {
			continue
		}

		federated := principal.Federated

		if other, taken := resources[federated.AdminResource]; taken {
			return fmt.Errorf(
				"principals %s and %s share admin_resource %q",
				other,
				principal.ID,
				federated.AdminResource,
			)
		}

		resources[federated.AdminResource] = principal.ID
	}

	for _, operation := range m.Operations {
		resource, _, _ := strings.Cut(operation.Resource, ":")

		owner, trust := resources[resource]
		if !trust {
			continue
		}

		principal, _ := m.PrincipalByID(owner)

		if !operation.isTrust() || operation.Principal != owner ||
			operation.Public || operation.Scope != "" ||
			operation.isMachine() ||
			operation.Permission != principal.Federated.AdminPermission {
			return fmt.Errorf(
				"operation %s is on the trust admin resource %q of %s: "+
					"only the generated trust operations (trust = "+
					"\"create\", \"list\" or \"delete\") of that principal "+
					"may use it, protected by permission %q",
				operation.ID(),
				resource,
				owner,
				principal.Federated.AdminPermission,
			)
		}
	}

	return nil
}

// federatedColumns lists the columns only generated federated enrollment
// writes besides the key and state: the assigned role.
func (m Manifest) federatedColumns(table Table) []string {
	var columns []string

	for _, principal := range m.Principals {
		if principal.IsFederated() && principal.Group() == table.Group &&
			principal.Table == table.Name {
			columns = append(columns, principal.Federated.RoleColumn)
		}
	}

	return columns
}
