package cli

import (
	"fmt"
	"slices"

	"github.com/plutoframework/cli/internal/frontend"
	"github.com/plutoframework/cli/internal/project"

	"github.com/spf13/cobra"
)

func frontendMenu(kind string) wizardModel {
	choices := []wizardChoice{
		{"Initialize a React frontend", "frontend-init"},
		{"Add a frontend component", "frontend-component"},
		{"Add authentication screens", "frontend-auth"},
	}
	if kind == "frontend-add" {
		choices = choices[1:]
	}

	m := wizardModel{
		kind:    kind,
		title:   "Build your frontend",
		width:   80,
		height:  24,
		menu:    true,
		context: "React / saved UI library / application-owned components",
		fields: []wizardField{
			choiceField(
				"action",
				"Choose an action",
				"Review settings before any files are written.",
				choices[0].value,
				choices...),
		},
		build: func(v map[string]string) ([]string, error) {
			return []string{
				v["action"],
			}, nil
		},
	}
	m.focus(0)

	return m
}

func frontendForm(
	model wizardModel,
	root string,
	m project.Manifest,
	found bool,
	cmd *cobra.Command,
	args []string,
) (wizardModel, error) {
	var local []string

	model.title = "Build your frontend"
	if m.Frontend != nil {
		model.context += " / UI: " + m.Frontend.UI
	}

	switch model.kind {
	case "frontend-init":

		// Inside an application the default stays the embedded frontend;
		// a separate repository is an explicit choice.
		location := "application"
		locations := []wizardChoice{
			{"Inside this application (" + m.Project.Name + ")", "application"},
			{"Separate repository (current directory)", "separate"},
		}

		if !found || seed(cmd, "api", "") != "" ||
			seed(cmd, "openapi", "") != "" {
			location = "separate"
		}

		if !found {
			locations = locations[1:]
		}

		model.fields = []wizardField{
			choiceField(
				"location",
				"Frontend location",
				"Separate repositories keep their own pluto.toml and read the "+
					"backend's OpenAPI. The backend is not modified.",
				location,
				locations...),
			textField(
				"api",
				"Backend checkout path (separate repository)",
				"Reads name, env prefix and auth settings. Leave blank to "+
					"use an OpenAPI URL instead.",
				seed(cmd, "api", ""),
			),
			textField(
				"openapi",
				"OpenAPI path or HTTPS URL (separate repository)",
				"Optional with a backend path; it defaults to "+
					"openapi/openapi.json there.",
				seed(cmd, "openapi", ""),
			),
			textField(
				"name",
				"Project name (separate repository without backend path)",
				"Lowercase kebab-case.",
				seed(cmd, "name", ""),
			),
			textField(
				"env-prefix",
				"Backend env prefix (separate repository without backend path)",
				"For example MY_API_.",
				seed(cmd, "env-prefix", ""),
			),
			choiceField(
				"ui",
				"Component library",
				"Future generators reuse this choice. Migration is explicit.",
				seed(cmd, "ui", "native"),
				wizardChoice{
					"Native controls (smallest dependency set)",
					"native",
				},
				wizardChoice{
					"HeroUI v3",
					"heroui-v3",
				},
				wizardChoice{"shadcn (application-owned source)", "shadcn"},
			),
			textField(
				"directory",
				"Frontend directory",
				"Single project-relative directory.",
				seed(cmd, "directory", "web"),
			),
			boolField(
				"auth",
				"Include auth screens",
				"Requires an existing local-credential backend; never "+
					"enables credential issuance.",
				seed(cmd, "auth", "false"),
			),
		}
	case "frontend-component":
		model.fields = []wizardField{
			textField(
				"name",
				"Component name",
				"Lowercase kebab-case, for example purchase-form.",
				argAt(args, 0, ""),
			),
		}

		if source := seed(cmd, "from", ""); source != "" {
			if cmd.Flags().Changed("kind") {
				return model, fmt.Errorf(
					"--from and --kind are mutually exclusive",
				)
			}

			model.context += " / registry: " + source

			break
		}

		kind := choiceField(
			"kind",
			"Component kind",
			"Choose a built-in or a local item for your saved UI library.",
			seed(cmd, "kind", "form"),
			wizardChoice{"Form", "form"},
			wizardChoice{"Button", "button"},
			wizardChoice{"Input", "input"},
			wizardChoice{"Card", "card"},
			wizardChoice{"Dialog", "dialog"},
		)

		if m.Frontend != nil && len(m.Frontend.Registries) > 0 {
			var err error

			local, err = frontend.CompatibleRegistryItems(root, m)
			if err != nil {
				return model, err
			}

			if slices.Contains(local, kind.value) {
				return model, fmt.Errorf("use --from for a registry item")
			}

			for _, ref := range local {
				kind.choices = append(kind.choices, wizardChoice{
					label: ref + " [" + m.Frontend.UI + "] (local)",
					value: ref,
				})
			}
		}

		model.fields = append(model.fields, kind)
	default:
		model.fields = []wizardField{
			choiceField(
				"feature",
				"Feature",
				"Sign-in, enrollment, verification and recovery. Go owns "+
					"authentication.",
				"auth",
				wizardChoice{"Authentication", "auth"},
			),
		}
	}

	model.fields = append(
		model.fields,
		boolField(
			"no-install",
			"Skip dependency installation",
			"Normally installs pins, generates API types, formats and checks.",
			seed(cmd, "no-install", "false"),
		),
		boolField(
			"dry-run",
			"Preview only",
			"Offline preflight; no writes or tool execution.",
			seed(cmd, "dry-run", "false"),
		),
	)
	model.build = func(v map[string]string) ([]string, error) {
		result := []string{"frontend"}

		switch model.kind {
		case "frontend-init":
			if v["location"] == "separate" {
				if v["api"] == "" && v["openapi"] == "" {
					return nil, fmt.Errorf(
						"a separate repository needs a backend path or an " +
							"OpenAPI source",
					)
				}

				result = append(
					result,
					"init",
					"--ui="+v["ui"],
					"--auth="+v["auth"],
				)
				if v["api"] != "" {
					result = append(result, "--api="+v["api"])
				}

				for _, name := range []string{"openapi", "name", "env-prefix"} {
					if v[name] != "" {
						result = append(result, "--"+name+"="+v[name])
					}
				}

				break
			}

			candidate := m

			candidate.Frontend = &project.Frontend{
				Framework: "react",
				Directory: v["directory"],
				UI:        v["ui"],
				Version:   1,
				Auth:      v["auth"] == "true",
			}
			if err := candidate.Validate(); err != nil {
				return nil, err
			}

			result = append(
				result,
				"init",
				"--ui="+v["ui"],
				"--directory="+v["directory"],
				"--auth="+v["auth"],
			)
		case "frontend-component":
			if m.Frontend == nil {
				return nil, fmt.Errorf("run pluto frontend init first")
			}

			source := seed(cmd, "from", "")
			if slices.Contains(local, v["kind"]) {
				source = v["kind"]
			}

			if source != "" {
				if !project.FrontendName(v["name"]) {
					return nil, fmt.Errorf(
						"component name must be lowercase kebab-case",
					)
				}

				result = append(
					result,
					"add",
					"component",
					v["name"],
					"--from="+source,
				)
			} else {
				candidate := m
				f := *m.Frontend
				f.Components = append(
					append([]project.FrontendComponent(nil), f.Components...),
					project.FrontendComponent{Name: v["name"], Kind: v["kind"]},
				)

				candidate.Frontend = &f
				if err := candidate.Validate(); err != nil {
					return nil, err
				}

				result = append(
					result,
					"add",
					"component",
					v["name"],
					"--kind="+v["kind"],
				)
			}
		default:
			result = append(result, "add", "auth")
		}

		return append(
			result,
			"--no-install="+v["no-install"],
			"--dry-run="+v["dry-run"],
		), nil
	}

	return model, nil
}
