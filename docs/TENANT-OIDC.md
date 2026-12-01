# Per-tenant OIDC providers and the SSO-required password gate

`[auth.tenant_oidc]` is off unless declared; without it the output is
byte-identical to earlier releases. It needs the candidate profile, multi
tenancy, `--local-credentials` and a pluto-auth revision with the tenant
provider, tenant policy and sign-in gate APIs.

```toml
[auth.tenant_oidc]
# optional: providers_permission = "sso.providers.manage"
#           policy_permission    = "sso.policy.manage"
#           success_path         = "/"

[[roles]]
id = "sso_admin"
name = "SSO administrator"
description = "Manages tenant sign-in."
permissions = ["sso.providers.manage", "sso.policy.manage"]
```

Declare it with `pluto add blueprint` (it may join an existing `[auth]`). It
binds `methods/oidc` and `stores/postgres/oidc`: pass `--candidate-tenant-oidc`
to `pluto init` or `pluto migrate` so revisions resolve them, or add their pins.
Pin verification then also compiles a probe of the tenant and gate APIs, so
older pins are rejected; without the declaration nothing changes. Declaring it
on a pinned project re-runs that verification in `pluto add blueprint`.
`--candidate-tenant-oidc` with local sources binds the two modules before the
declaration exists; the undeclared project stays valid. `/sso/provider`,
`/sso/provider/*` and `/sso/policy` are reserved once declared.

Generated:

- Proposed migrations `NNN_oidc_providers.sql` and `NNN_tenant_policies.sql`
  (pluto-auth 007/008, with `db/down` reversals) at the next free numbers, for
  review like the row-level-security ones. `pluto generate` proposes them if
  missing, and a declared runtime role is granted both tables.
- Per-tenant `POST /auth/sso/begin` and `GET /auth/sso/callback`
  (`oidc.TenantService`, `oidchttp.NewTenant`). The tenant key and callback URL
  come only from authored functions; the landing path is fixed by the manifest.
  The same fenced manager issues the session; `[auth.events]` records
  `oidc_login`.
- RBAC-gated administration, browser session only: `/sso/provider` (GET, POST,
  PUT, DELETE), `/sso/provider/rotate-secret|disable|enable`, `/sso/policy`
  (GET, PUT). The tenant is the authored `TenantKey` of the request, mapped by
  the authored `TenantID`; the gate verifies the live session, membership and
  the declared permission there (both permissions join the catalog and roles may
  grant them). No body field names a tenant or actor. Each change goes through
  `oidc.TenantAdmin`, which records an `oidc.Event` to the authored
  `AdminEvents` sink with the verified subject as `Actor`; refused or invalid
  changes record nothing. Client secrets are sealed and never returned.
- One `password.SignInGate`, built once and passed to the local store
  (`WithSignInGate`) and the password lifecycle; `NewService` refuses a store
  that enforces another instance, and the device overlay forwards it. The CLI
  composes no second-factor store: pass `tenant.gate` to one you add. Members of
  an SSO-required tenant get the generic 401 unless the authored `Exempt`
  predicate allows it; each exemption is a `password.EventSSOExemptSignIn`.

The authored half is `Integrations.TenantOIDC` in
`internal/auth/credentials/integrations.go` (created once, never overwritten):
`TenantKey`, `RedirectURL`, `TenantID`, `Membership`, `PasswordEvents` and
`AdminEvents` are required, `Exempt` and `HTTPClient` optional. The runtime
refuses to start without them or without `<PREFIX>TENANT_OIDC_TRANSACTION_KEY`
and `<PREFIX>TENANT_OIDC_SECRET_KEY` (base64, 32 bytes). The seam may import
`pluto-auth/methods/oidc` for the event type only. `Membership` and `Exempt` run
inside the sign-in transaction: keep them fast, never call the auth store.
Limits: one provider per tenant; enabling SSO revokes no session; the seam
cannot read the database, so membership is application state it supplies.
