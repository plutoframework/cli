package project

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

// deliverySenderRule is the diagnostic of the sender role boundary.
const deliverySenderRule = "ARCH614"

// inspectDeliverySender confines one authored sender file (ARCH614). The
// sender is a capability-less role: it may use the standard library, its own
// generated message package and third-party delivery clients, and nothing
// that reads application data, reads the environment or holds authority.
func inspectDeliverySender(
	file *candidateSource,
	name, module string,
	emit func(id string, pos token.Pos, message, repair string),
) {
	for _, spec := range file.tree.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}

		reason := deliverySenderImport(path, name, module)
		if reason == "" {
			continue
		}

		emit(
			deliverySenderRule,
			spec.Pos(),
			"authored sender for delivery "+name+" imports "+path+": "+
				reason,
			"A sender receives the decoded message and its settings from "+
				"generated wiring. Use the standard library (not os), the "+
				"delivery's own generated messages package and third-party "+
				"delivery clients such as net/smtp; it cannot import "+
				"application packages, scope, storage, database clients or "+
				"Pluto authority modules.",
		)
	}

	ast.Inspect(file.tree, func(node ast.Node) bool {
		if function, ok := node.(*ast.FuncDecl); ok &&
			function.Recv == nil && function.Name.Name == "init" {
			emit(
				"ARCH611",
				function.Pos(),
				"authored sender for delivery "+name+" declares init",
				"Remove init; the sender is invoked only from generated "+
					"wiring.",
			)
		}

		return true
	})
}

// deliverySenderImport explains why a sender may not import path, or returns
// the empty string when the import is allowed.
func deliverySenderImport(path, name, module string) string {
	switch {
	case path == "C" || path == "unsafe" || path == "reflect" ||
		path == "plugin":
		return "unsafe or dynamic code escapes the role"
	case path == module+"/"+deliveryMessagesDir+name:
		return ""
	case path == module || strings.HasPrefix(path, module+"/"):
		return "application packages (models, ports, logic, rules, " +
			"adapters, scope, storage, domain) are unreachable"
	case path == "github.com/plutoframework" ||
		strings.HasPrefix(path, "github.com/plutoframework/"):
		return "Pluto authority modules are unreachable"
	case candidateDataPackage(path) || deliveryDatabaseClient(path):
		return "database and cache clients are unreachable"
	case deliveryEnvironmentPackage(path):
		return "the environment and operating system are read by " +
			"generated wiring, not by the sender"
	}

	return ""
}

// deliveryEnvironmentPackage lists the standard-library packages through
// which a sender could read the environment or the host.
func deliveryEnvironmentPackage(path string) bool {
	return path == "os" || strings.HasPrefix(path, "os/") ||
		path == "syscall" || strings.HasPrefix(path, "syscall/") ||
		path == "io/ioutil" || path == "runtime/debug"
}

// deliveryDatabaseClient lists common database clients beyond the data
// packages every authored role is already denied.
func deliveryDatabaseClient(path string) bool {
	for _, prefix := range []string{
		"github.com/lib/pq",
		"github.com/go-sql-driver/",
		"github.com/mattn/go-sqlite3",
		"github.com/jmoiron/sqlx",
		"github.com/go-redis/",
		"github.com/uptrace/bun",
		"github.com/gocql/",
		"modernc.org/sqlite",
		"gorm.io/",
		"go.mongodb.org/",
		"go.etcd.io/",
	} {
		if path == prefix || strings.HasPrefix(path, prefix) {
			return true
		}
	}

	return false
}

// checkDeliverySenders reports a declared delivery whose sender file does not
// declare the exported function the generated contract asserts.
func checkDeliverySenders(
	m Manifest,
	files []*candidateSource,
	add func(id, path string, line int, message, repair string),
) {
	declared := map[string]bool{}

	for _, file := range files {
		for _, declaration := range file.tree.Decls {
			if function, ok := declaration.(*ast.FuncDecl); ok &&
				function.Recv == nil {
				declared[file.directory+"#"+function.Name.Name] = true
			}
		}
	}

	for _, delivery := range m.Deliveries {
		directory := deliverySendersDir + delivery.Name
		if declared[directory+"#Send"] {
			continue
		}

		add(
			"ARCH611",
			deliverySenderFile(delivery.Name),
			1,
			"authored sender Send is not declared for delivery "+
				delivery.Name,
			"Declare func Send in "+directory+" with the shape asserted "+
				"by contract_gen.go; the generated worker calls only that "+
				"function.",
		)
	}
}
