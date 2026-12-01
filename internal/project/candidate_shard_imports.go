package project

import (
	"bytes"
	"go/format"
	"go/scanner"
	"go/token"
)

// candidateImport is one importable package of the generated factory files.
// name is the identifier the generated code uses to qualify it.
type candidateImport struct {
	name, path string
	aliased    bool
}

// candidateWithImports completes a factory file body with the package clause
// and exactly the imports the body qualifies. Unused imports never compile,
// so each file imports only what it uses.
func candidateWithImports(m Manifest, body []byte) ([]byte, error) {
	_, qualifiers := candidateIdentifiers(body)

	var source bytes.Buffer

	source.WriteString("package app\n\nimport (\n")

	for _, item := range candidateImportCatalog(m) {
		if !qualifiers[item.name] {
			continue
		}

		if item.aliased {
			source.WriteString("\t" + item.name + " ")
		}

		source.WriteString("\t\"" + item.path + "\"\n")
	}

	source.WriteString(")\n")
	source.Write(body)

	return format.Source(source.Bytes())
}

// candidateIdentifiers lists the identifiers a Go fragment uses and the
// subset it qualifies with a selector, for example the pool in pool.Close.
// Names reached through a selector are not identifiers of their own. Strings
// and comments never count.
func candidateIdentifiers(source []byte) (used, qualifiers map[string]bool) {
	used = map[string]bool{}
	qualifiers = map[string]bool{}

	files := token.NewFileSet()

	var lexer scanner.Scanner

	lexer.Init(
		files.AddFile("", files.Base(), len(source)),
		source,
		nil,
		0,
	)

	previous := token.ILLEGAL
	name := ""

	for {
		_, current, literal := lexer.Scan()
		if current == token.EOF {
			break
		}

		if current == token.PERIOD && previous == token.IDENT && name != "" {
			qualifiers[name] = true
		}

		name = ""

		if current == token.IDENT && previous != token.PERIOD {
			used[literal] = true
			name = literal
		}

		previous = current
	}

	return used, qualifiers
}

// candidateImportCatalog lists every package a factory file may import.
func candidateImportCatalog(m Manifest) []candidateImport {
	module := m.Project.Module
	catalog := []candidateImport{
		{name: "context", path: "context"},
		{name: "errors", path: "errors"},
		{name: "slog", path: "log/slog"},
		{name: "http", path: "net/http"},
		{name: "sync", path: "sync"},
		{name: "time", path: "time"},
		{name: "chi", path: "github.com/go-chi/chi/v5"},
		{name: "pgxpool", path: "github.com/jackc/pgx/v5/pgxpool"},
		{
			name:    "auth",
			path:    "github.com/plutoframework/pluto-auth",
			aliased: true,
		},
		{
			name: "httpauth",
			path: "github.com/plutoframework/pluto-auth/httpauth",
		},
		{
			name:    "authstore",
			path:    "github.com/plutoframework/pluto-auth/stores/postgres",
			aliased: true,
		},
		{name: "cache", path: "github.com/plutoframework/pluto-core/cache"},
		{
			name:    "identitygate",
			path:    "github.com/plutoframework/pluto-rbac/identity",
			aliased: true,
		},
		{
			name:    "rbac",
			path:    "github.com/plutoframework/pluto-rbac",
			aliased: true,
		},
		{
			name:    "jobs",
			path:    "github.com/plutoframework/pluto-jobs",
			aliased: true,
		},
		{
			name:    "jobspostgres",
			path:    "github.com/plutoframework/pluto-jobs/stores/postgres",
			aliased: true,
		},
		{
			name:    "idempostgres",
			path:    "github.com/plutoframework/pluto-core/stores/postgres",
			aliased: true,
		},
		{name: "access", path: module + "/internal/access"},
		{name: "config", path: module + "/internal/config"},
		{name: "transport", path: module + "/internal/transport"},
		{name: "features", path: module + "/internal/features"},
		{name: "identity", path: module + "/internal/storage/identity"},
		{name: "paths", path: module + "/internal/paths"},
		{name: "tenantindex", path: module + "/internal/storage/tenantindex"},
		{name: "machineauth", path: module + "/internal/storage/machineauth"},
		{
			name:    "machineports",
			path:    module + "/internal/ports/machineauth",
			aliased: true,
		},
	}

	if m.Capabilities.LocalCredentials {
		catalog = append(
			catalog,
			candidateImport{
				name: "credentials",
				path: module + "/internal/auth/credentials",
			},
		)
	} else {
		catalog = append(
			catalog,
			candidateImport{
				name:    "authpostgres",
				path:    "github.com/plutoframework/pluto-auth/stores/postgres",
				aliased: true,
			},
		)
	}

	if m.hasTrustOperations() {
		catalog = append(
			catalog,
			candidateImport{name: "scope", path: module + "/internal/scope"},
		)
	}

	if m.AuthEventsOn() {
		if operation, ok := m.Operation(m.Auth.Events.Operation); ok {
			catalog = append(
				catalog,
				candidateImport{
					name:    "authEventModels",
					path:    module + "/internal/models/" + operation.Group,
					aliased: true,
				},
			)
		}
	}

	return append(catalog, candidateGroupImports(m)...)
}

// candidateGroupImports lists the per-group packages under their aliases.
func candidateGroupImports(m Manifest) []candidateImport {
	seen := map[string]bool{}
	groups := []string{}

	add := func(group string) {
		if group != "" && !seen[group] {
			seen[group] = true

			groups = append(groups, group)
		}
	}

	for _, resource := range m.Resources {
		add(resource.Group)
	}

	for _, operation := range m.Operations {
		add(operation.Group)
	}

	for _, entry := range m.Endpoints {
		add(entry.Group)
	}

	for _, job := range m.Jobs {
		add(job.Group)
	}

	module := m.Project.Module
	imports := []candidateImport{}

	for _, group := range groups {
		for _, item := range []struct {
			alias, path string
		}{
			{"domain", "internal/domain/"},
			{"data", "internal/storage/"},
			{"lookup", "internal/storage/"},
			{"operations", "internal/operations/"},
			{"effects", "internal/infrastructure/"},
			{"handlers", "internal/handlers/"},
			{"jobs", "internal/jobs/"},
			{"logic", "internal/logic/"},
		} {
			imports = append(imports, candidateImport{
				name:    group + item.alias,
				path:    module + "/" + item.path + group,
				aliased: true,
			})
		}
	}

	return imports
}
