package project

import "strings"

func addOIDCRequirements(m Manifest, files map[string][]byte) {
	if !m.Capabilities.OIDC {
		return
	}

	files["go.mod"] = []byte(string(files["go.mod"]) + `
require (
 github.com/plutoframework/pluto-auth/methods/oidc v0.1.1
 github.com/plutoframework/pluto-auth/stores/postgres/oidc v0.1.1
 github.com/coreos/go-oidc/v3 v3.21.0 // indirect
 github.com/go-jose/go-jose/v4 v4.1.4 // indirect
 golang.org/x/oauth2 v0.36.0 // indirect
)
`)
	files["go.sum"] = []byte(string(files["go.sum"]) + oidcGoSum)
	files[".env.example"] = []byte(
		string(files[".env.example"]) + strings.ReplaceAll(`
# OIDC is disabled until explicitly enabled and configured behind browser TLS.
APP_OIDC_ENABLED=false
APP_OIDC_ALLOW_ENROLLMENT=false
# APP_OIDC_ISSUER=https://accounts.google.com
# APP_OIDC_CLIENT_ID=
# APP_OIDC_CLIENT_SECRET= (secret manager)
# APP_OIDC_CALLBACK_URL=https://app.example/auth/oidc/callback
# APP_OIDC_ENCRYPTION_KEY= (base64-encoded random 32 bytes; secret manager)
`, "APP_", m.Project.EnvPrefix),
	)
}

const oidcGoSum = `github.com/coreos/go-oidc/v3 v3.21.0 h1:wZo4Q9Pum8dYEj0eMUPrqR+kvuGkeUplbLpNCkBqoWM=
github.com/coreos/go-oidc/v3 v3.21.0/go.mod h1:DYCf24+ncYi+XkIH97GY1+dqoRlbaSI26KVTCI9SrY4=
github.com/davecgh/go-spew v1.1.0/go.mod h1:J7Y8YcW2NihsgmVo/mv3lAwl/skON4iLHjSsI+c5H38=
github.com/davecgh/go-spew v1.1.1 h1:vj9j/u1bqnvCEfJOwUhtlOARqs3+rkHYY13jYWTU97c=
github.com/davecgh/go-spew v1.1.1/go.mod h1:J7Y8YcW2NihsgmVo/mv3lAwl/skON4iLHjSsI+c5H38=
github.com/go-jose/go-jose/v4 v4.1.4 h1:moDMcTHmvE6Groj34emNPLs/qtYXRVcd6S7NHbHz3kA=
github.com/go-jose/go-jose/v4 v4.1.4/go.mod h1:x4oUasVrzR7071A4TnHLGSPpNOm2a21K9Kf04k1rs08=
github.com/jackc/pgpassfile v1.0.0 h1:/6Hmqy13Ss2zCq62VdNG8tM1wchn8zjSGOBJ6icpsIM=
github.com/jackc/pgpassfile v1.0.0/go.mod h1:CEx0iS5ambNFdcRtxPj5JhEz+xB6uRky5eyVu/W2HEg=
github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 h1:iCEnooe7UlwOQYpKFhBabPMi4aNAfoODPEFNiAnClxo=
github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761/go.mod h1:5TJZWKEWniPve33vlWYSoGYefn3gLQRzjfDlhSJ9ZKM=
github.com/jackc/pgx/v5 v5.11.0 h1:IzBBtyK9AHqf98cctWFifYSci2hgQR/cd56wB4p+ogg=
github.com/jackc/pgx/v5 v5.11.0/go.mod h1:mal1tBGAFfLHvZzaYh77YS/eC6IX9OWbRV1QIIM0Jn4=
github.com/jackc/puddle/v2 v2.2.2 h1:PR8nw+E/1w0GLuRFSmiioY6UooMp6KJv0/61nB7icHo=
github.com/jackc/puddle/v2 v2.2.2/go.mod h1:vriiEXHvEE654aYKXXjOvZM39qJ0q+azkZFrfEOc3H4=
github.com/plutoframework/pluto-auth v0.4.1-0.20261129064153-a6336774984b h1:UcNoE2RPqQ+cqyTBe6fFTishm9/cv26V09n6Z5yPqLk=
github.com/plutoframework/pluto-auth v0.4.1-0.20261129064153-a6336774984b/go.mod h1:HQZU04XbBCfkfALpO4twiunihATxfNdH7jIrzpBAyDA=
github.com/plutoframework/pluto-auth/methods/oidc v0.1.1 h1:TnOTFOJv2gNrXQe0WSpj6MBkY1Kwogh5CpTEa8Y77cg=
github.com/plutoframework/pluto-auth/methods/oidc v0.1.1/go.mod h1:IFHcmb9Q2FgrbJEUhg4B4WGKiWKR5aDq1XyoQU75qTw=
github.com/plutoframework/pluto-auth/methods/password v0.4.1-0.20261129064153-a6336774984b h1:SmYpjL/HL9Trgw0DLJCWjONiPlca05ljIjUHjqWHCqs=
github.com/plutoframework/pluto-auth/methods/password v0.4.1-0.20261129064153-a6336774984b/go.mod h1:eqRcl5kkKiLlAS17EjvpevZRIlJwcb8H4/UTIjuRyZo=
github.com/plutoframework/pluto-auth/stores/postgres v0.5.1-0.20261129064153-a6336774984b h1:ytXtOSGrHyx3o3yc8AEPpAX7CPJ9Ju1G/gi8QfjGn1I=
github.com/plutoframework/pluto-auth/stores/postgres v0.5.1-0.20261129064153-a6336774984b/go.mod h1:w/M+oSaf9u6BwZ/EjYZ03GmGD0KeJf4VtT2+ymQAsGs=
github.com/plutoframework/pluto-auth/stores/postgres/oidc v0.1.1 h1:HUp3CJQgcFqQaWxqD8m4yJaB6xPwyeHVF0Dn6aW2xxc=
github.com/plutoframework/pluto-auth/stores/postgres/oidc v0.1.1/go.mod h1:PztNVg8YL8PLLOOgkmMP2mcxEfzjR+8jadJZlnm4rgU=
github.com/pmezard/go-difflib v1.0.0 h1:4DBwDE0NGyQoBHbLQYPwSUPoCMWR5BEzIk/f1lZbAQM=
github.com/pmezard/go-difflib v1.0.0/go.mod h1:iKH77koFhYxTK1pcRnkKkqfTogsbg7gZNVY4sRDYZ/4=
github.com/stretchr/objx v0.1.0/go.mod h1:HFkY916IF+rwdDfMAkV7OtwuqBVzrE8GR6GFx+wExME=
github.com/stretchr/testify v1.11.1 h1:7s2iGBzp5EwR7/aIZr8ao5+dra3wiQyKjjFuvgVKu7U=
github.com/stretchr/testify v1.11.1/go.mod h1:wZwfW3scLgRK+23gO65QZefKpKQRnfz6sD981Nm4B6U=
github.com/stretchr/testify v1.3.0/go.mod h1:M5WIy9Dh21IEIfnGCwXGc5bZfKNJtfHm1UVUgZn+9EI=
github.com/stretchr/testify v1.7.0/go.mod h1:6Fq8oRcR53rry900zMqJjRRixrwX3KX962/h/Wwjteg=
golang.org/x/crypto v0.55.0 h1:+KWHjbgOaAQ66dh/YlkZKHlz9ZUlq61AFirAR9ntP8M=
golang.org/x/crypto v0.55.0/go.mod h1:uq0V9dE/fzQuJtbnL+2EhWOE63vo164FY8xqEnV9xis=
golang.org/x/oauth2 v0.36.0 h1:peZ/1z27fi9hUOFCAZaHyrpWG5lwe0RJEEEeH0ThlIs=
golang.org/x/oauth2 v0.36.0/go.mod h1:YDBUJMTkDnJS+A4BP4eZBjCqtokkg1hODuPjwiGPO7Q=
golang.org/x/sync v0.22.0 h1:SZjpbeLmrCk4xhRSZFNZW5gFUeCeFgjekvI/+gfScek=
golang.org/x/sync v0.22.0/go.mod h1:9xrNwdLfx4jkKbNva9FpL6vEN7evnE43NNNJQ2LF3+0=
golang.org/x/sys v0.47.0 h1:o7XGOvZQCADBQQ4Y7VNq2dRWQR7JmOUW8Kxx4ZsNgWs=
golang.org/x/sys v0.47.0/go.mod h1:4GL1E5IUh+htKOUEOaiffhrAeqysfVGipDYzABqnCmw=
golang.org/x/text v0.41.0 h1:vz/seA0lnX87Othu2f/0L24RcgrXD9/YFTSuGjj3rH8=
golang.org/x/text v0.41.0/go.mod h1:jvf1O8ajNzZqhSrQBPbutR/EB83Cc0CFrezNQIwbb5M=
gopkg.in/check.v1 v0.0.0-20161208181325-20d25e280405/go.mod h1:Co6ibVJAznAaIkqp8huTwlJQCZ016jof/cbN4VW5Yz0=
gopkg.in/yaml.v3 v3.0.0-20200313102051-9f266ea9e77c/go.mod h1:K4uyk7z7BCEPqu6E+C64Yfv1cQ7kz7rIZviUmN+EgEM=
gopkg.in/yaml.v3 v3.0.1 h1:fxVm/GzAzEWqLHuvctI91KS9hhNmmWOoWu0XTYJS7CA=
gopkg.in/yaml.v3 v3.0.1/go.mod h1:K4uyk7z7BCEPqu6E+C64Yfv1cQ7kz7rIZviUmN+EgEM=
`

// addTenantOIDCEnvironment documents the process-level keys of declared
// per-tenant OIDC. Provider records are configured through the administration
// operations and stored sealed in the database, never in the environment.
func addTenantOIDCEnvironment(m Manifest, files map[string][]byte) {
	if !m.TenantOIDCOn() {
		return
	}

	files[".env.example"] = []byte(
		string(files[".env.example"]) + strings.ReplaceAll(`
# Per-tenant OIDC ([auth.tenant_oidc]): both keys are required at startup and
# come from a secret manager. Providers are managed through /sso/provider.
# APP_TENANT_OIDC_TRANSACTION_KEY= (base64-encoded random 32 bytes)
# APP_TENANT_OIDC_SECRET_KEY= (base64-encoded random 32 bytes)
# APP_TENANT_OIDC_SECRET_KEY_ID=1
APP_TENANT_OIDC_ALLOW_ENROLLMENT=false
`, "APP_", m.Project.EnvPrefix),
	)
}
