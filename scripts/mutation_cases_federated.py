"""Mutation cases for federated machine enrollment trust and keys."""

cases = [
    (
        "federated token id is global across tenants",
        "internal/project/candidate_machine_federated.go",
        "PRIMARY KEY (principal, issuer, jti)",
        "PRIMARY KEY (tenant_id, principal, issuer, jti)",
        "./internal/project#TestFederatedManagedRender",
    ),
    (
        "federated audience is bound to the tenant",
        "internal/project/templates/candidate_machine_federated.go.tmpl",
        'return audience + ":" + url.QueryEscape(tenant)',
        "return audience",
        "./internal/project#TestFederatedVerifierRuns",
    ),
    (
        "federated trust lookup is narrowed by audience",
        "internal/project/templates/candidate_machine_federated.go.tmpl",
        "AND audience = ANY($3) ",
        "",
        "./internal/project#TestFederatedManagedRender",
    ),
    (
        "federated key set maximum staleness",
        "internal/project/templates/candidate_machine_jwt.go.tmpl",
        "now.Sub(entry.fetched) >= c.ttl+c.maxStale",
        "false",
        "./internal/project#TestFederatedVerifierRuns",
    ),
    (
        "federated trust admin permission",
        "internal/project/manifest_federated.go",
        "operation.Permission != principal.Federated.AdminPermission",
        "false",
        "./internal/project#TestFederatedManifestRejections",
    ),
    (
        "federated trust methods are bound to the admin resource",
        "internal/project/templates/candidate_machine_federated.go.tmpl",
        "resource == config.adminResource",
        "true",
        "./internal/project#TestFederatedVerifierRuns",
    ),
    (
        "federated tenant share of the key fetch budget",
        "internal/project/templates/candidate_machine_jwt.go.tmpl",
        "len(share) >= c.tenantBurst",
        "false",
        "./internal/project#TestFederatedVerifierRuns",
    ),
    (
        "federated token id outlives the configured leeway",
        "internal/project/templates/candidate_machine_federated.go.tmpl",
        "return tok.expires.Add(leeway + jtiMargin).UTC()",
        "return tok.expires.Add(jtiMargin).UTC()",
        "./internal/project#TestFederatedVerifierRuns",
    ),
]
