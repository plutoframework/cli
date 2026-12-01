# Integration tokens and custom wire profiles

Two independent candidate-profile features for service integrations such as a
SCIM client or a provisioning webhook. They compose, but neither needs the
other. The general candidate reference is [CANDIDATE.md](CANDIDATE.md); the CLI
reference is [REFERENCE.md](REFERENCE.md).

Both features need the candidate boundary profile. Integration principals also
need `tenancy = "multi"`; a custom wire profile on a user-session route does not.
The pinned pluto-auth revision includes integration tokens (pluto-auth#24 with the store
pins of #25 to #27), so a generated application depends on that revision for
the root, password and Postgres modules.

## Integration principal

A service caller is neither a user nor an enrolled machine. It holds a
long-lived bearer token that a trusted operator issued for one tenant. An
`[[integrations]]` entry maps that kind of token to one declared service role:

```toml
[[roles]]
id = "scim_service"
name = "SCIM provisioning client"
description = "Service role of the identity provider's SCIM client."
permissions = ["scim.users.read", "scim.users.write"]

[[integrations]]
name = "scim"                # principal label stored with every token
role = "scim_service"        # the only role the principal is granted
groups = ["scim"]            # optional: mark every operation of these groups
```

- `name` is a lowercase identifier and the principal label of each token. A
  token issued under another label never runs the route.
- `role` must be a declared `[[roles]]` entry that lists permissions itself. The
  declaration never assigns the role to a user, and the principal never gains a
  membership.
- A route is marked either by `groups` on the integration or by
  `auth = "integration:<name>"` on one operation. A group never overrides an
  operation that names another authentication, and two integrations cannot
  claim one group. An integration no operation uses is rejected.

An integration operation must be `body = "authored"`, protected (not `public`),
tenant bound (`resource` with `resource_policy = "tenant"`) and carry a
`permission` that its integration role lists directly. It has exactly one HTTP
endpoint, cannot be a stream, a job or an agent tool, and takes no system
`scope`. Without `wire = "custom"` it is the usual single object read or JSON
write with the default envelope; an integration write uses
`idempotency = "exempt"` with a `replay_reason`, and `{segments}` in its path
need `wire = "custom"`. Validation fails with the operation, declaration and
reason named.

### What the generated code enforces

Generated routes authenticate with `pluto-auth`'s `RequireService`:

- A valid, live token for the request's tenant runs the operation. The tenant is
  the one the token was issued for. A request may omit `X-Tenant-ID`; one that
  names another tenant is rejected with 403 before authored code runs.
- A revoked, rotated-away or unknown token, a malformed or duplicate
  `Authorization` header, any session cookie, and a user session token sent as a
  bearer token are rejected with 401. The default error envelope is kept.
- A live token of another principal label is rejected with 403.
- Authority is exactly the mapped role: the gate resolves that role's
  permissions in the token's tenant (a role resolver that returns only the
  mapped role) and applies the tenant resource policy before the body runs.
  `DB.Read` and `DB.Write` recheck both inside the body.

The body receives a `scope.Execution` whose `SubjectID()` is the token id and
whose tenant is the token's. Authored code cannot construct it: calling
`scope.BindService` or importing `internal/access` is rejected like the machine
capabilities (ARCH603, ARCH604, ARCH610).

### Issuing and revoking tokens

Tokens are issued by trusted operator code, never by a request. The generated
runtime exposes the pluto-auth service:

```go
issued, err := runtime.Integrations().Issue(ctx, "tenant-id", "scim")
// issued.Secret is shown once; only its digest is stored.
err = runtime.Integrations().Revoke(ctx, issued.Token.ID)
```

The tenant argument must come from the operator, never from client input.
Revocation and rotation apply to the next request; a request that already
authenticated is not cancelled. The generated migration
`db/migrations/091_integration_tokens.sql` (framework key `integration_tokens`,
copied from pluto-auth migration 006) creates `pluto_auth_integration_tokens`;
it holds digests only and is applied explicitly like every other migration. The
default number 091 is fixed. An app that already holds a 091 migration (device
grants at 090 plus any later framework migration) shares the number, and
migration validation reports the clash. Set another number with
`[migrations.framework] integration_tokens = "NNN"` and rename the file. The
runtime role migration grants it when `[database] runtime_role` is declared.

The OpenAPI document marks these routes with the `integrationToken` bearer
scheme and `x-pluto-integration: <name>`.

## Custom wire profile

By default an authored operation answers with a generated envelope: `{"data":
...}` on success and `{"error": {...}}` on failure. A protocol that fixes its
own bodies, status codes and Content-Type opts out per operation:

```toml
[[operations]]
group = "scim"
action = "GetUser"
permission = "scim.users.read"
idempotency = "none"
body = "authored"
wire = "custom"
resource = "scim.users"
resource_policy = "tenant"
ports = ["scim.Directory"]
```

A `wire = "custom"` operation:

- is authored, protected and not a stream, machine route, job or agent tool, and
  it replaces the generated models: omit `response`, `input`, `output`, `item`,
  `query`, `path` and `collection`. A write uses `idempotency = "exempt"`
  because the generated replay store keeps only default envelopes.
- has exactly one HTTP endpoint whose method matches `write`. The endpoint path
  may contain `{segments}`; they reach the body as raw strings.
- works with either authentication: a user session or an integration token.

The body is `func(ctx, e scope.Execution, p Ports, in scope.WireRequest)
(scope.WireResponse, error)`:

```go
type WireRequest struct {
	Method, Path string
	Query        url.Values
	Header       http.Header       // never Authorization or Cookie
	PathValues   map[string]string // raw {segments} of the route
	Body         []byte            // bounded by the server body limit
}

type WireResponse struct {
	Status      int
	ContentType string
	Header      http.Header // a few extra headers; framing and cookies are refused
	Body        []byte
}
```

The generated handler writes `Status`, `ContentType` and `Body` exactly, with
no envelope, for success and for protocol errors alike: author a 404 or 409 as
a `WireResponse`. An empty `ContentType` stays unset. A response outside status
200 to 599, or one that sets a reserved header, is a server fault and answers
with the default internal-error envelope instead of partial output. Return the
`error` only for faults you do not author (a data access denied by the live
gate, a failed query); it uses the default error envelope.

### Order of checks

Everything that decides whether authored code may run stays generated and runs
first: the route gate (session or integration token), the tenant binding, the
permission and the resource policy. The handler also bounds and reads the body
before the gate, so an oversized body is a default-envelope 413. A rejection by
any of these keeps the default error envelope, so authored code never sees an
unauthenticated, wrong-tenant or unauthorized request.

## Example

`internal/cli/testdata/scim` holds a SCIM 2.0 style user directory: a Users
list with `filter=userName eq "..."`, get, create and patch behind an
integration token, all with a custom wire profile, plus one default-envelope
audit route marked on its own operation. `TestCandidateSCIMEndToEnd` generates
it, runs `pluto vet` and the generated tests, which cover valid tokens, tokens
for another tenant, revoked and unknown tokens, session cookies, user bearer
tokens, exact bytes and Content-Type of success and error responses, and that
rejected requests never reach authored code.
