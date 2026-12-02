package project

import (
	"fmt"
	"path/filepath"
	"strings"
)

// CandidateManagedPaths is derived from the exact same render plan used for
// integrity checking. Existing files never become trusted merely by existing.
func CandidateManagedPaths(m Manifest) (map[string]bool, error) {
	files, err := candidateManaged(m)
	if err != nil {
		return nil, err
	}

	paths := map[string]bool{}
	for path := range files {
		paths[filepath.ToSlash(path)] = true
	}

	return paths, nil
}

func candidateManaged(m Manifest) (map[string][]byte, error) {
	files, err := managedPublished(m)
	if err != nil {
		return nil, err
	}

	foundation, err := candidateFoundation(m)
	if err != nil {
		return nil, err
	}

	for path, source := range foundation {
		files[path] = source
	}

	resources := map[string]ResourceContract{}
	for _, resource := range m.Resources {
		resources[resource.ID()] = resource
		data := dataFor(m, Endpoint{})

		data.Resource = resource
		for _, contract := range m.OperationContracts {
			if contract.Resource == resource.ID() {
				data.ContractOperations = append(
					data.ContractOperations,
					contract,
				)
			}
		}

		for _, effect := range m.Effects {
			for _, contract := range data.ContractOperations {
				if effect.Operation == contract.ID {
					data.ContractEffects = append(data.ContractEffects, effect)
				}
			}
		}

		for _, item := range []struct {
			path, name string
		}{
			{
				"internal/domain/" + resource.Group + "/" + strings.ToLower(
					resource.Name,
				) + "_contract_gen.go",
				"candidate_domain.go",
			},
			{
				"internal/ports/" + resource.Group + "/" + strings.ToLower(
					resource.Name,
				) + "_ports_gen.go",
				"candidate_ports.go",
			},
			{
				"internal/storage/" + resource.Group + "/" + strings.ToLower(
					resource.Name,
				) + "_data_gen.go",
				"candidate_data.go",
			},
			{
				"internal/storage/" + resource.Group + "/" + strings.ToLower(
					resource.Name,
				) + "_reads_gen.go",
				"candidate_reads.go",
			},
			{
				"db/migrations/100_" + resource.Group + "_" + strings.ToLower(
					resource.Name,
				) + ".sql",
				"candidate_schema.sql",
			},
		} {
			source, err := render(item.name, data)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", item.path, err)
			}

			files[item.path] = source
		}
	}

	contracts := map[string]OperationContract{}
	for _, contract := range m.OperationContracts {
		contracts[contract.ID] = contract
	}

	authored, err := candidateAuthoredManaged(m)
	if err != nil {
		return nil, err
	}

	for path, source := range authored {
		files[path] = source
	}

	delivery, err := candidateDeliveryManaged(m)
	if err != nil {
		return nil, err
	}

	for path, source := range delivery {
		files[path] = source
	}

	system, err := candidateSystemManaged(m)
	if err != nil {
		return nil, err
	}

	for path, source := range system {
		files[path] = source
	}

	machine, err := candidateMachineManaged(m)
	if err != nil {
		return nil, err
	}

	for path, source := range machine {
		files[path] = source
	}

	service, err := candidateServiceManaged(m)
	if err != nil {
		return nil, err
	}

	for path, source := range service {
		files[path] = source
	}

	for _, operation := range m.Operations {
		if operation.outsideContracts() {
			continue
		}

		contract := contracts[operation.ID()]
		data := dataFor(m, operation.Endpoint())
		data.Resource = resources[contract.Resource]
		data.Contract = contract

		data.ContractEffects = m.Effects

		for _, item := range []struct {
			path, name string
		}{
			{
				"internal/models/" + operation.Group + "/" + strings.ToLower(
					operation.Action,
				) + ".go",
				"candidate_models.go",
			},
			{
				"internal/operations/" +
					operation.Group +
					"/" +
					strings.ToLower(

						operation.Action,
					) + "_gate_gen.go",

				"candidate_gate.go",
			},
			{
				"internal/operations/" +
					operation.Group +
					"/" +
					strings.ToLower(

						operation.Action,
					) + "_workflow_gen.go",

				"candidate_workflow.go",
			},
		} {

			// Authored operations get their models from the seam generator.
			if operation.isAuthored() && item.name == "candidate_models.go" {
				continue
			}

			source, err := render(item.name, data)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", item.path, err)
			}

			files[item.path] = source
		}

		if contract.Kind == "effect" {
			source, err := render("candidate_effect.go", data)
			if err != nil {
				return nil, err
			}

			path := "internal/infrastructure/" + data.Resource.Group + "/" +
				operation.Group + "_" + strings.ToLower(operation.Action) +
				"_delivery_gen.go"
			files[path] = source
		}
	}

	for _, entry := range m.Endpoints {
		view, err := m.OperationEndpoint(entry)
		if err != nil {
			return nil, err
		}

		data := dataFor(m, view)
		data.Contract = contracts[entry.Operation]
		data.Resource = resources[data.Contract.Resource]

		var source []byte

		if system, ok := m.Operation(entry.Operation); ok &&
			system.Scope != "" {
			source, err = systemHandler(m, system)
		} else if authored, ok := m.Operation(entry.Operation); ok &&
			authored.isWire() {
			source, err = wireHandler(m, authored, entry)
		} else if authored, ok := m.Operation(entry.Operation); ok &&
			authored.isStream() && authored.isMachine() {
			source, err = machineStreamHandler(m, authored, entry)
		} else if authored, ok := m.Operation(entry.Operation); ok &&
			authored.isStream() {
			source, err = streamHandler(m, authored, entry)
		} else if authored, ok := m.Operation(entry.Operation); ok &&
			authored.isMachine() {
			source, err = machineHandler(m, authored)
		} else if authored, ok := m.Operation(entry.Operation); ok &&
			authored.isAuthored() {
			source, err = seamHandler(m, authored)
		} else {
			source, err = render("candidate_handler.go", data)
		}

		if err != nil {
			return nil, err
		}

		files["internal/handlers/"+entry.Group+"/"+strings.ToLower(
			entry.Action,
		)+".go"] = source
	}

	seamModels, err := candidateSeamModels(m)
	if err != nil {
		return nil, err
	}

	for path, source := range seamModels {
		files[path] = source
	}

	for _, job := range m.Jobs {
		data, err := jobData(m, job)
		if err != nil {
			return nil, err
		}

		data.Contract = contracts[job.Operation]
		data.Resource = resources[data.Contract.Resource]
		data.MaxAttempts = job.MaxAttempts

		source, err := render("candidate_job.go", data)
		if err != nil {
			return nil, err
		}

		files["internal/jobs/"+job.Group+"/"+strings.ToLower(
			job.Action,
		)+".go"] = source
	}

	for _, entry := range m.Agents {
		data, err := agentData(m, entry)
		if err != nil {
			return nil, err
		}

		data.Contract = contracts[entry.Operation]
		data.Resource = resources[data.Contract.Resource]

		source, err := render("candidate_agent.go", data)
		if err != nil {
			return nil, err
		}

		files["internal/agents/"+entry.Group+"/"+strings.ToLower(
			entry.Action,
		)+".go"] = source
	}

	caller, err := render("candidate_caller.go", dataFor(m, Endpoint{}))
	if err != nil {
		return nil, err
	}

	files["internal/access/caller_gen.go"] = caller

	runtime, err := candidateRuntime(m)
	if err != nil {
		return nil, err
	}

	files[candidateRuntimeFile] = runtime

	shards, err := candidateShards(m)
	if err != nil {
		return nil, err
	}

	for path, source := range shards {
		files[path] = source
	}

	if m.Capabilities.LocalCredentials {
		for path, name := range candidateCredentialLayout() {
			source, err := render(name, dataFor(m, Endpoint{}))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}

			files[path] = source
		}

		if m.AuthEventsOn() {
			source, err := render(
				"candidate_auth_events.go",
				dataFor(m, Endpoint{}),
			)
			if err != nil {
				return nil, fmt.Errorf("auth events: %w", err)
			}

			files["internal/app/candidate_auth_events_gen.go"] = source
		}
	}

	if m.DeviceOn() {
		for path, name := range candidateDeviceLayout() {
			source, err := render(name, dataFor(m, Endpoint{}))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}

			files[path] = source
		}
	}

	if m.TenantOIDCOn() {
		for path, name := range candidateTenantOIDCLayout() {
			source, err := render(name, dataFor(m, Endpoint{}))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}

			files[path] = source
		}
	}

	adapterFiles, err := candidateAdapterFiles(m)
	if err != nil {
		return nil, err
	}

	for path, source := range adapterFiles {
		files[path] = source
	}

	files["internal/app/routes_gen.go"] = []byte("package app\n")
	files["internal/app/app.go"] = []byte("package app\n")
	files["internal/app/worker.go"] = []byte("package app\n")

	files["internal/app/worker_runtime_gen.go"] = []byte("package app\n")
	for path := range files {
		if strings.HasPrefix(path, "internal/background/") {
			files[path] = []byte("package background\n")
		}
	}

	roles, err := candidateRoleSource(m)
	if err != nil {
		return nil, err
	}

	files["internal/access/roles.go"] = roles

	var memberships []byte
	if m.Memberships != nil {
		memberships, err = candidateAppMemberships(m)
	} else {
		memberships, err = render(
			"candidate_memberships.go",
			dataFor(m, Endpoint{}),
		)
	}

	if err != nil {
		return nil, err
	}

	files["internal/storage/identity/memberships_gen.go"] = memberships

	if len(m.Tables) > 0 {
		files["internal/storage/postgres/runtime_role_gen.go"] = candidateRuntimeRoleGuard(
			m,
		)
	}

	if m.Memberships == nil {
		files["db/migrations/099_memberships.sql"] = candidateMembershipsSchema
	}

	for _, item := range []struct {
		path, name string
	}{
		{
			"cmd/api/main.go",
			"candidate_main.go",
		},
		{
			"cmd/worker/main.go",
			"candidate_worker_main.go",
		},
	} {
		source, err := render(item.name, dataFor(m, Endpoint{}))
		if err != nil {
			return nil, err
		}

		files[item.path] = source
	}

	for path, source := range files {
		if strings.HasSuffix(path, ".go") {
			formatted, err := formatGenerated(source, m.Project.Module)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}

			files[path] = append(
				[]byte("// Code generated by Pluto; DO NOT EDIT.\n"),
				formatted...)

			if err := checkCandidateShard(path, files[path]); err != nil {
				return nil, err
			}
		}
	}

	applyFrameworkMigrations(m, files)

	return files, nil
}

// CandidateCredentialSeam is the single authored local-credential integration
// file. It is created once and never regenerated; canonical checks restrict
// what its package may import instead of trusting its content.
const CandidateCredentialSeam = "internal/auth/credentials/" +
	"integrations.go"

func candidateCredentialLayout() map[string]string {
	return map[string]string{
		"internal/app/candidate_credentials_gen.go": "candidate_" +
			"credentials.go",
		"internal/auth/credentials/contract_gen.go": "candidate_" +
			"integrations.go",
		"internal/storage/identity/attempts_gen.go": "candidate_limiter.go",
		"db/migrations/008_credential_attempts.sql": "candidate_attempts_" +
			"schema.sql",
	}
}

// candidateDeviceLayout lists the managed files of the declared device
// authorization grant ([auth.device]); see manifest_authdevice.go.
func candidateDeviceLayout() map[string]string {
	return map[string]string{
		"internal/app/candidate_device_gen.go": "candidate_device.go",
		"internal/access/delegation_gen.go":    "candidate_delegation.go",
		"internal/paths/device.go":             "device_paths.go",
		"db/migrations/090_device_grants.sql":  "device_schema.sql",
	}
}

// candidateTenantOIDCLayout lists the managed files of declared per-tenant
// OIDC ([auth.tenant_oidc]); see manifest_tenantoidc.go. The provider and
// policy migrations are proposed, not managed.
func candidateTenantOIDCLayout() map[string]string {
	return map[string]string{
		"internal/app/candidate_tenantoidc_gen.go": "candidate_tenantoidc.go",
		"internal/paths/tenantoidc.go":             "tenantoidc_paths.go",
		"internal/config/tenantoidc.go":            "tenantoidc_config.go",
	}
}
