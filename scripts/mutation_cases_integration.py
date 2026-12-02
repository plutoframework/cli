"""Mutation cases for integration principals and custom wire profiles."""

cases = [
    (
        "integration principal rejects duplicate names",
        "internal/project/manifest_integration.go",
        "if seen[integration.Name] {",
        "if false {",
        "./internal/project#TestIntegrationManifestRejections",
    ),
    (
        "integration principal must be used",
        "internal/project/manifest_integration.go",
        "if m.integrationUses(integration.Name) == 0 {",
        "if false {",
        "./internal/project#TestIntegrationManifestRejections",
    ),
    (
        "integration service role grants permissions directly",
        "internal/project/manifest_integration.go",
        "if len(role.Permissions) == 0 {",
        'if role.ID == "" && len(role.Permissions) == 0 {',
        "./internal/project#TestIntegrationManifestRejections",
    ),
    (
        "integration gate rejects tokens of another principal",
        "internal/project/templates/candidate_service_gate.go.tmpl",
        "if caller.Principal() != {{.Action}}Integration {",
        "if caller.Principal() == {{.Action}}Integration {",
        "./internal/project#TestIntegrationGenerationRendersTheGateAndTheWire",
    ),
    (
        "integration authorizer binds the token tenant",
        "internal/project/templates/candidate_service_access.go.tmpl",
        "rbac.Options{RequireTenant: true})",
        "rbac.Options{RequireTenant: false})",
        "./internal/project#TestIntegrationGenerationRendersTheGateAndTheWire",
    ),
    (
        "integration routes require the service transport",
        "internal/project/templates/register.go.tmpl",
        "secured = reg.Services.RequireService(invoke)",
        "secured = invoke",
        "./internal/project#TestIntegrationGenerationRendersTheGateAndTheWire",
    ),
    (
        "wire handler verifies the service caller first",
        "internal/project/templates/candidate_wire_handler.go.tmpl",
        "caller, err := access.ServiceCallerFromHTTP(",
        "caller, err := access.CallerFromHTTP(",
        "./internal/project#TestIntegrationGenerationRendersTheGateAndTheWire",
    ),
    (
        "wire handler writes the authored response exactly",
        "internal/project/templates/candidate_wire_handler.go.tmpl",
        "transport.WriteWire(",
        "transport.JSON(",
        "./internal/project#TestIntegrationGenerationRendersTheGateAndTheWire",
    ),
]
