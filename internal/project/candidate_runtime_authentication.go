package project

import "bytes"

// writeRuntimeAuthentication writes how NewCandidateRuntime obtains its
// authentication: local credentials compose the one fenced session issuer
// (with the per-tenant OIDC composition and its one sign-in gate when
// declared); the published account profile uses the session-only store.
func writeRuntimeAuthentication(source *bytes.Buffer, m Manifest, local bool) {
	switch {
	case local && m.TenantOIDCOn():
		source.WriteString(
			`
	tenantSSO, err := newCandidateTenantSSO(
		pool,
		cfg.TenantOIDC,
		integrations.TenantOIDC,
	)
	if err != nil {
		return nil, err
	}

	authentication, err := newCandidateAuthentication(
		ctx,
		cfg,
		pool,
		memberships,
		integrations,
		tenantSSO,
	)
	if err != nil {
		return nil, err
	}
`,
		)
	case local:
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
	default:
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
}

// writeTenantAdministration mounts the RBAC-gated provider and policy
// operations of declared per-tenant OIDC.
func writeTenantAdministration(source *bytes.Buffer) {
	source.WriteString(
		`
	tenantAdmin, err := tenantSSO.administration(
		authorizer,
		authentication.Manager,
		memberships,
	)
	if err != nil {
		return nil, err
	}

	registerCandidateTenantAdmin(reg, tenantAdmin, cfg.Server.BodyLimit)
`,
	)
}
