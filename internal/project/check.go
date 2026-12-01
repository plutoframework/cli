package project

import (
	"context"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const LintVersion = "2.15.0"

func Run(
	ctx context.Context,
	root string,
	out, errOut io.Writer,
	name string,
	args ...string,
) error {
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = root
	command.Stdout = out

	command.Stderr = errOut
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}

	return nil
}

func linter(ctx context.Context) (string, error) {
	path, err := exec.LookPath("golangci-lint")
	if err == nil {
		data, versionErr := exec.CommandContext(
			ctx,
			path,
			"version",
			"--short",
		).
			Output()
		if versionErr == nil && strings.TrimSpace(string(data)) == LintVersion {
			return path, nil
		}
	}

	return "", fmt.Errorf(
		"golangci-lint %s is required on PATH; install from https://"+
			"github.com/golangci/golangci-lint/releases/tag/v%s or use "+
			"mise exec golangci-lint@%s -- pluto fmt/vet",
		LintVersion,
		LintVersion,
		LintVersion,
	)
}

func Format(ctx context.Context, root string, out, errOut io.Writer) error {
	tool, err := linter(ctx)
	if err != nil {
		return err
	}

	for _, args := range [][]string{
		{"fmt", "./cmd/...", "./internal/..."},
		{
			"run",
			"--enable-only",
			"wsl_v5",
			"--fix",
			"./cmd/...",
			"./internal/...",
		},
		{"fmt", "./cmd/...", "./internal/..."},
	} {
		if err := Run(ctx, root, out, errOut, tool, args...); err != nil {
			return err
		}
	}

	return nil
}

func Vet(
	ctx context.Context,
	root string,
	m Manifest,
	out, errOut io.Writer,
) error {
	if err := Contracts(root, m); err != nil {
		return err
	}

	for _, diagnostic := range InspectArchitecture(root).Diagnostics {
		if diagnostic.ID == "ARCH401" {
			return fmt.Errorf(
				"architecture: %s:%d: %s: %s; %s",
				diagnostic.File,
				diagnostic.Line,
				diagnostic.ID,
				diagnostic.Message,
				diagnostic.Repair,
			)
		}
	}

	tool, err := linter(ctx)
	if err != nil {
		return err
	}

	command := exec.CommandContext(
		ctx,
		tool,
		"fmt",
		"--diff",
		"./cmd/...",
		"./internal/...",
	)
	command.Dir = root
	command.Stderr = errOut

	diff, err := command.Output()
	if err != nil {
		return fmt.Errorf("formatter check: %w", err)
	}

	if len(diff) > 0 {
		_, _ = out.Write(diff)
		return fmt.Errorf("formatting differs; run pluto fmt")
	}

	for _, step := range []struct {
		name string
		args []string
	}{
		{tool, []string{"run", "./cmd/...", "./internal/..."}},
		{"go", []string{"vet", "./cmd/...", "./internal/..."}},
		{"go", []string{"test", "./cmd/...", "./internal/..."}},
		{"go", []string{"run", "./cmd/openapi", "-check"}},
	} {
		if err := Run(
			ctx,
			root,
			out,
			errOut,
			step.name,
			step.args...); err != nil {
			return err
		}
	}

	return nil
}

// Contracts intentionally uses ordinary Go parsing/import reachability, not a
// custom semantic linter. Files are visited in lexical order for stable errors.
func Contracts(root string, m Manifest) error {
	if err := m.Validate(); err != nil {
		return err
	}

	module, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return err
	}

	if !strings.Contains(string(module), "module "+m.Project.Module+"\n") {
		return fmt.Errorf("go.mod module does not match pluto.toml")
	}

	managed, err := Managed(m)
	if err != nil {
		return err
	}

	lock, locked, err := ReadLock(root)
	if err != nil {
		return err
	}

	names := []string{}
	for path := range managed {
		names = append(names, path)
	}

	sort.Strings(names)

	for _, path := range names {
		safe, err := SafePath(root, path)
		if err != nil {
			return err
		}

		current, err := os.ReadFile(safe)
		if err != nil {
			return err
		}

		if !Equivalent(current, managed[path]) {
			return contractDiffers(path, current, lock, locked)
		}
	}

	imports := map[string][]string{}

	err = filepath.WalkDir(
		root,
		func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}

			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}

			if entry.IsDir() {
				if relative == ".git" {
					return filepath.SkipDir
				}

				if m.Frontend != nil &&
					strings.HasPrefix(
						relative,
						m.Frontend.Directory+string(filepath.Separator),
					) {
					switch entry.Name() {
					case "node_modules",
						"dist",
						".cert",
						"coverage",
						"test-results",
						"playwright-report":
						return filepath.SkipDir
					}
				}

				return nil
			}

			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("project symlink refused: %s", relative)
			}

			// Keep npm's machine-owned resolution graph in its standard format.
			if m.Frontend != nil &&
				relative == filepath.Join(
					m.Frontend.Directory,
					"package-lock.json",
				) {
				return nil
			}

			// The generated contract grows with the endpoint count and is
			// regenerated, never edited, so it has no line ceiling. The
			// manifest declares every contract of the application in one
			// file, so it has none either.
			if relative == filepath.Join("openapi", "openapi.json") ||
				relative == "pluto.toml" {
				return nil
			}

			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}

			if strings.ContainsRune(string(data), 0) {
				return nil
			}

			lines := strings.Count(string(data), "\n")
			if len(data) > 0 && data[len(data)-1] != '\n' {
				lines++
			}

			if lines > 1000 {
				return fmt.Errorf(
					"%s: %d lines exceeds hard 1000-line limit",
					relative,
					lines,
				)
			}

			if !strings.HasSuffix(path, ".go") {
				return nil
			}

			tree, err := parser.ParseFile(
				token.NewFileSet(),
				path,
				data,
				parser.AllErrors,
			)
			if err != nil {
				return err
			}

			dir := filepath.ToSlash(filepath.Dir(relative))
			key := m.Project.Module + "/" + dir

			for _, spec := range tree.Imports {
				imported, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}

				imports[key] = append(imports[key], imported)
			}

			return nil
		},
	)
	if err != nil {
		return err
	}

	packages := []string{}
	for name := range imports {
		packages = append(packages, name)
	}

	sort.Strings(packages)

	for _, start := range packages {
		relative := strings.TrimPrefix(start, m.Project.Module+"/")
		kind := ""

		switch {
		case relative == "internal/operations" || strings.HasPrefix(
			relative,
			"internal/operations/",
		):
			kind = "operations"
		case relative == "internal/handlers" || strings.HasPrefix(
			relative,
			"internal/handlers/",
		):
			kind = "handlers"
		case relative == "internal/paths":
			kind = "paths"
		}

		if kind == "" {
			continue
		}

		seen := map[string]bool{}

		var visit func(string) error

		visit = func(current string) error {
			if seen[current] {
				return nil
			}

			seen[current] = true
			dependencies := append([]string(nil), imports[current]...)
			sort.Strings(dependencies)

			for _, dependency := range dependencies {
				local := strings.TrimPrefix(dependency, m.Project.Module+"/")
				database := dependency == "database/sql" ||
					strings.HasPrefix(dependency, "github.com/jackc/") ||
					strings.HasPrefix(local, "internal/storage")

				http := dependency == "net/http" ||
					strings.HasPrefix(dependency, "net/http/") ||
					strings.HasPrefix(dependency, "github.com/go-chi/") ||
					strings.HasPrefix(local, "internal/transport") ||
					strings.HasPrefix(local, "internal/handlers") ||
					strings.HasPrefix(local, "internal/app")
				if kind == "operations" && (database || http) ||
					kind == "handlers" && database ||
					kind == "paths" &&
						(http || database || strings.HasPrefix(
							local,
							"internal/operations",
						)) {
					return fmt.Errorf(
						"architecture: %s reaches forbidden import %s "+
							"through %s",
						start,
						dependency,
						current,
					)
				}

				// The sealed scope package is the declared capability
				// surface; its driver imports are not charged to its users.
				if local == scopeDir ||
					strings.HasPrefix(local, scopeDir+"/") {
					continue
				}

				if strings.HasPrefix(dependency, m.Project.Module+"/") {
					if err := visit(dependency); err != nil {
						return err
					}
				}
			}

			return nil
		}
		if err := visit(start); err != nil {
			return err
		}
	}

	// Dependency rules are shared with the standalone read-only inspector.
	// Manifest and classification migration diagnostics remain inspection-only.
	for _, diagnostic := range InspectArchitecture(root).Diagnostics {
		if diagnostic.ID == "ARCH101" ||
			strings.HasPrefix(diagnostic.ID, "ARCH2") ||
			strings.HasPrefix(
				diagnostic.ID,
				"ARCH30",
			) || strings.HasPrefix(
			diagnostic.ID,
			"ARCH50",
		) || strings.HasPrefix(
			diagnostic.ID,
			"ARCH6",
		) {
			return fmt.Errorf(
				"architecture: %s:%d: %s: %s; %s",
				diagnostic.File,
				diagnostic.Line,
				diagnostic.ID,
				diagnostic.Message,
				diagnostic.Repair,
			)
		}
	}

	return nil
}

// contractDiffers explains a managed file that is not the current render. A
// file that still matches the lock was written by an older pluto and only
// needs regeneration; anything else is a hand edit.
func contractDiffers(
	path string,
	current []byte,
	lock Lock,
	locked bool,
) error {
	switch {
	case lock.Matches(path, current):
		return fmt.Errorf(
			"generated file is stale: %s was written by an older pluto "+
				"and is unedited; run pluto generate",
			path,
		)
	case !locked:
		return fmt.Errorf(
			"generated contract differs: %s; restore generated content, "+
				"or if an older pluto rendered it run pluto generate "+
				"--adopt --dry-run, review, then --adopt",
			path,
		)
	default:
		return fmt.Errorf(
			"generated contract differs: %s; restore generated content "+
				"or intentionally migrate metadata",
			path,
		)
	}
}
