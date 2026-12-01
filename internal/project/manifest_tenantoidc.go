package project

import (
	"fmt"
	"regexp"
	"strings"
)

// Defaults of the declared per-tenant OIDC administration permissions.
const (
	TenantOIDCProvidersPermission = "sso.providers.manage"
	TenantOIDCPolicyPermission    = "sso.policy.manage"
	tenantOIDCSuccessPath         = "/"
	maxTenantOIDCSuccessPath      = 200
)

var tenantOIDCPermission = regexp.MustCompile(
	`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`,
)

// AuthTenantOIDC declares per-tenant OIDC providers and the SSO-required
// password sign-in gate. It is off unless [auth.tenant_oidc] is present; a
// project without it generates exactly what it did before.
//
// The declaration generates the per-tenant begin and callback handlers, the
// RBAC-gated provider and policy administration operations and one password
// sign-in gate shared by the local store and the password lifecycle. The
// tenant key, the callback URL, tenant membership, the break-glass exemption
// and every audit sink are authored functions supplied through the credential
// integration seam; no generated handler reads a tenant from request input.
type AuthTenantOIDC struct {

	// ProvidersPermission gates create, update, rotate, enable, disable,
	// delete and read of the tenant provider.
	ProvidersPermission string `toml:"providers_permission,omitempty"`

	// PolicyPermission gates the SSO-required policy.
	PolicyPermission string `toml:"policy_permission,omitempty"`

	// SuccessPath is the fixed local path the browser lands on after sign-in.
	SuccessPath string `toml:"success_path,omitempty"`
}

// TenantOIDCOn reports whether the manifest declares per-tenant OIDC.
func (m Manifest) TenantOIDCOn() bool {
	return m.Auth != nil && m.Auth.TenantOIDC != nil
}

// Providers is the effective permission of provider administration.
func (t AuthTenantOIDC) Providers() string {
	if t.ProvidersPermission == "" {
		return TenantOIDCProvidersPermission
	}

	return t.ProvidersPermission
}

// Policy is the effective permission of the SSO-required policy.
func (t AuthTenantOIDC) Policy() string {
	if t.PolicyPermission == "" {
		return TenantOIDCPolicyPermission
	}

	return t.PolicyPermission
}

// Success is the effective fixed post-sign-in path.
func (t AuthTenantOIDC) Success() string {
	if t.SuccessPath == "" {
		return tenantOIDCSuccessPath
	}

	return t.SuccessPath
}

// TenantOIDCPermissions lists the permissions the declaration adds to the
// catalog, or nothing when the declaration is off.
func (m Manifest) TenantOIDCPermissions() []string {
	if !m.TenantOIDCOn() {
		return nil
	}

	permissions := []string{m.Auth.TenantOIDC.Providers()}
	if policy := m.Auth.TenantOIDC.Policy(); policy != permissions[0] {
		permissions = append(permissions, policy)
	}

	return permissions
}

// BoundaryBindings is the boundary profile with the modules the declarations
// need: per-tenant OIDC binds the OIDC method and store modules.
func (m Manifest) BoundaryBindings() BoundaryProfile {
	return m.Boundary.WithTenantOIDC(m.Boundary.TenantOIDC || m.TenantOIDCOn())
}

func validateAuthTenantOIDC(m Manifest) error {
	if !m.TenantOIDCOn() {
		return nil
	}

	declared := *m.Auth.TenantOIDC

	if m.Boundary.Mode != "candidate" {
		return fmt.Errorf(
			"[auth.tenant_oidc] requires the candidate boundary profile")
	}

	if m.Capabilities.Tenancy != "multi" {
		return fmt.Errorf(
			"[auth.tenant_oidc] requires multi tenancy: a provider belongs " +
				"to one tenant")
	}

	if !m.Capabilities.LocalCredentials {
		return fmt.Errorf(
			"[auth.tenant_oidc] requires --local-credentials: the SSO " +
				"gate guards the shared password account store")
	}

	for name, permission := range map[string]string{
		"providers_permission": declared.Providers(),
		"policy_permission":    declared.Policy(),
	} {
		if len(permission) > 100 || !tenantOIDCPermission.MatchString(
			permission,
		) {
			return fmt.Errorf(
				"[auth.tenant_oidc] %s %q must be a dotted lowercase "+
					"permission such as %s",
				name,
				permission,
				TenantOIDCProvidersPermission,
			)
		}
	}

	return validateTenantOIDCSuccess(declared.Success())
}

func validateTenantOIDCSuccess(path string) error {
	if len(path) > maxTenantOIDCSuccessPath || !strings.HasPrefix(path, "/") ||
		strings.HasPrefix(path, "//") || strings.ContainsAny(
		path,
		"\\?#",
	) {
		return fmt.Errorf(
			"[auth.tenant_oidc] success_path must be a fixed local path " +
				"without a query or fragment")
	}

	for _, r := range path {
		if r < 0x21 || r == 0x7f {
			return fmt.Errorf(
				"[auth.tenant_oidc] success_path must be printable " +
					"without spaces")
		}
	}

	return nil
}

// tenantOIDCReservedPath reports the administration routes a declared
// [auth.tenant_oidc] generates, which declared endpoints must not claim.
func tenantOIDCReservedPath(path string) bool {
	path = canonicalRoute(path)

	return path == "/sso/provider" || path == "/sso/policy" ||
		strings.HasPrefix(path, "/sso/provider/")
}
