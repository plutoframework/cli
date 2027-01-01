package cli

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/plutoframework/cli/internal/project"

	tea "github.com/charmbracelet/bubbletea"
)

func TestFrontendWizardReusesRawCommands(t *testing.T) {
	t.Setenv("CI", "")

	root := frontendApp(t, true)

	var output bytes.Buffer

	options := Options{
		Directory: root,
		In:        strings.NewReader(""),
		Out:       &output,
		Err:       &output,
		terminal: func(io.Reader, io.Writer) bool {
			return true
		},
		wizard: func(
			_ context.Context,
			_ io.Reader,
			_ io.Writer,
			m wizardModel,
		) (
			wizardModel,
			error,
		) {
			values := map[string]string{"no-install": "true"}

			switch m.kind {
			case "frontend":
				values["action"] = "frontend-init"
			case "frontend-init":
				values["ui"] = "shadcn"
				values["auth"] = "true"
			case "frontend-add":
				values["action"] = "frontend-component"
			case "frontend-component":
				values["name"] = "purchase-form"
				values["kind"] = "form"
			}

			return acceptWizard(t, m, values), nil
		},
	}
	for _, args := range [][]string{{"frontend"}, {"frontend", "add"}} {
		cmd := New(options)
		cmd.SetArgs(args)

		if err := cmd.ExecuteContext(context.Background()); err != nil {
			t.Fatal(err, output.String())
		}
	}

	_, m, err := project.Discover(root)
	if err != nil || m.Frontend == nil || m.Frontend.UI != "shadcn" ||
		!m.Frontend.Auth ||
		len(m.Frontend.Components) != 1 {
		t.Fatalf("wizard dispatch: %+v %v", m.Frontend, err)
	}

	if !strings.Contains(output.String(), "Equivalent command:") {
		t.Fatal(output.String())
	}
}

func TestFrontendWizardPreservesRegistry(t *testing.T) {
	t.Setenv("CI", "")

	root := registryApp(t)

	var output bytes.Buffer

	command := New(Options{
		Directory: root,
		In:        strings.NewReader(""),
		Out:       &output,
		Err:       &output,
		terminal: func(io.Reader, io.Writer) bool {
			return true
		},
		wizard: func(
			_ context.Context,
			_ io.Reader,
			_ io.Writer,
			model wizardModel,
		) (
			wizardModel,
			error,
		) {
			return acceptWizard(
				t,
				model,
				map[string]string{"name": "review", "no-install": "true"},
			), nil
		},
	})
	command.SetArgs(
		[]string{
			"frontend",
			"add",
			"component",
			"--from",
			"company/panel",
			"--interactive",
		},
	)

	if err := command.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err, output.String())
	}

	_, manifest, err := project.Discover(root)
	if err != nil || len(manifest.Frontend.Components) != 1 ||
		manifest.Frontend.Components[0].From != "company/panel" {
		t.Fatalf("lost registry: %v", err)
	}
}

func TestFrontendWizardDiscoversLocalComponents(t *testing.T) {
	t.Setenv("CI", "")

	root := registryApp(t)
	putRegistry(t, root, "registry.toml", `schema_version=1
[[items]]
name="panel"
profiles=["native","heroui-v3"]
files=[{source="panel.tsx.tmpl",target="components/<%.Symbol%>.tsx"}]
[[items]]
name="other"
profiles=["shadcn"]
files=[{source="panel.tsx.tmpl",target="components/<%.Symbol%>.tsx"}]
`)

	before := snapshot(t, root)
	raw := mustInvoke(
		t, root, "frontend", "add", "component", "review",
		"--from=company/panel", "--no-install", "--dry-run",
	)

	var output bytes.Buffer

	options := Options{
		Directory: filepath.Join(root, "web"),
		In:        strings.NewReader(""),
		Out:       &output,
		Err:       &output,
		terminal: func(io.Reader, io.Writer) bool {
			return true
		},
		wizard: func(
			_ context.Context,
			_ io.Reader,
			_ io.Writer,
			m wizardModel,
		) (wizardModel, error) {
			m = wizardKey(m, tea.KeyMsg{Type: tea.KeyEnter})
			m = wizardKey(m, tea.KeyMsg{Type: tea.KeyUp})

			view := m.View()
			if !strings.Contains(view, "> company/panel [heroui-v3]") ||
				strings.Contains(view, "company/other") {
				t.Fatal(view)
			}

			m.height = 17
			if view := m.View(); !strings.Contains(view, "> company/panel") ||
				strings.Contains(view, "  Form") {
				t.Fatal(view)
			}

			return acceptWizard(t, m, map[string]string{
				"dry-run":    "true",
				"no-install": "true",
			}), nil
		},
	}

	run := func() error {
		cmd := New(options)
		cmd.SetArgs([]string{
			"frontend", "add", "component", "review", "--interactive",
		})

		return cmd.ExecuteContext(context.Background())
	}
	if err := run(); err != nil {
		t.Fatal(err, output.String())
	}

	if !strings.Contains(output.String(), "'--from=company/panel'") ||
		strings.Contains(output.String(), "--kind") ||
		!strings.HasSuffix(output.String(), raw) {
		t.Fatalf("wizard %q, raw %q", output.String(), raw)
	}

	assertUnchanged(t, before, snapshot(t, root))

	options.wizard = func(
		_ context.Context, _ io.Reader, _ io.Writer, m wizardModel,
	) (wizardModel, error) {
		return wizardKey(m, tea.KeyMsg{Type: tea.KeyEsc}), nil
	}

	if err := run(); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("cancel: %v", err)
	}

	assertUnchanged(t, before, snapshot(t, root))

	putRegistry(t, root, "registry.toml", "schema_version=2\n")

	before = snapshot(t, root)
	if err := run(); err == nil ||
		!strings.Contains(err.Error(), "schema_version") {
		t.Fatalf("malformed registry: %v", err)
	}

	assertUnchanged(t, before, snapshot(t, root))
}
