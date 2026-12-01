package project

import (
	"fmt"
)

// Generated output of integration-token principals and custom wire profiles:
// the service access package, the token migration, the wire transport helper
// and the handlers of custom-wire operations.

const (
	serviceAccessFile        = "internal/access/service_gen.go"
	wireTransportFile        = "internal/transport/wire_gen.go"
	integrationMigrationFile = "db/migrations/091_integration_tokens.sql"
)

// wireSpec is the template view of one custom-wire operation handler.
type wireSpec struct {
	Group  string
	Module string
	Action string
	Symbol string

	// Service marks an integration-token route; otherwise the caller is a
	// user session.
	Service bool

	// PathValues are the {segments} of the endpoint path.
	PathValues []string
}

// candidateServiceManaged renders the shared files of both features.
func candidateServiceManaged(m Manifest) (map[string][]byte, error) {
	files := map[string][]byte{}
	data := dataFor(m, Endpoint{})

	if m.HasIntegration() {
		for path, name := range map[string]string{
			serviceAccessFile:        "candidate_service_access.go",
			integrationMigrationFile: "candidate_integration_schema.sql",
		} {
			source, err := render(name, data)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}

			files[path] = source
		}
	}

	if m.hasWire() {
		source, err := render("candidate_wire_transport.go", data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", wireTransportFile, err)
		}

		files[wireTransportFile] = source
	}

	return files, nil
}

// wireHandler renders the HTTP handler of a custom-wire operation. The caller
// is verified first, the body is size limited and read as bytes, the
// generated gate authorizes the request, and only then does authored code run.
func wireHandler(
	m Manifest,
	operation Operation,
	entry Endpoint,
) ([]byte, error) {
	spec := wireSpec{
		Group:      operation.Group,
		Module:     m.Project.Module,
		Action:     operation.Action,
		Symbol:     symbol(operation.Endpoint()),
		Service:    operation.isIntegration(),
		PathValues: pathSegments(entry.Path),
	}

	return seamTemplate("candidate_wire_handler.go", spec)
}

// integrationField is the runtime struct field that holds the integration
// token service; it is empty without a declared integration.
func integrationField(m Manifest) string {
	if !m.HasIntegration() {
		return ""
	}

	return "\tcandidateRuntimeIntegrations *auth.Integrations\n"
}

// integrationAccessor is the runtime method that exposes the integration
// token service to trusted operator code: issuing, rotating and revoking
// tokens never happens through a request.
func integrationAccessor(m Manifest) string {
	if !m.HasIntegration() {
		return ""
	}

	return `
// Integrations issues, rotates and revokes integration tokens. Call it only
// from trusted operator code, never with a client-supplied tenant.
func (r *CandidateRuntime) Integrations() *auth.Integrations {
	return r.candidateRuntimeIntegrations
}

`
}

// integrationSetup composes the token store, the token service and the
// transport that authenticates integration-token routes. It reuses the
// session manager and trusted origins but accepts no cookie.
func integrationSetup(m Manifest) string {
	if !m.HasIntegration() {
		return ""
	}

	return `
	integrationStore, err := authstore.NewIntegrationStore(pool)
	if err != nil {
		return nil, err
	}

	serviceTokens, err := auth.NewIntegrations(integrationStore, time.Now)
	if err != nil {
		return nil, err
	}

	services, err := httpauth.New(authentication.Manager, httpauth.Config{
		TrustedOrigins: cfg.Auth.TrustedOrigins,
		Integrations:   serviceTokens,
		WriteError: func(
			w http.ResponseWriter,
			r *http.Request,
			status int,
			code string,
		) {
			transport.Error(w, r, status, code)
		},
	})
	if err != nil {
		return nil, err
	}

	runtime.candidateRuntimeIntegrations = serviceTokens
`
}

// integrationRegistrar is the registrar field that authenticates
// integration-token routes.
func integrationRegistrar(m Manifest) string {
	if !m.HasIntegration() {
		return ""
	}

	return "\t\tServices: services,\n"
}
