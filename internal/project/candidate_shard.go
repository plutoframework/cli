package project

import (
	"bytes"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

const (
	candidateShardPrefix = "internal/app/candidate_operations_"
	candidateShardSuffix = "_gen.go"

	// candidateShardLimit is the hard line ceiling every generated file keeps.
	candidateShardLimit = 1000
)

// CandidateLegacyFactory is the single file earlier CLIs generated for the
// whole runtime factory. Regeneration retires it in favor of the root factory
// and the group shards.
const CandidateLegacyFactory = "internal/app/candidate_operations_gen.go"

// legacyFactoryPath returns the path of the retired single-file factory when
// it exists and the lock still recognizes it as unedited. A copy the lock does
// not recognize is refused: it was edited by hand and would redeclare the
// factory types next to the root file.
func legacyFactoryPath(root string, lock Lock) (string, bool, error) {
	path, err := SafePath(root, CandidateLegacyFactory)
	if err != nil {
		return "", false, err
	}

	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", false, nil
	}

	if err != nil {
		return "", false, err
	}

	if !lock.Matches(CandidateLegacyFactory, data) {
		return "", false, fmt.Errorf(
			"%s is the retired single-file factory but does not match the "+
				"managed lock; remove it and run pluto generate",
			CandidateLegacyFactory,
		)
	}

	return path, true, nil
}

// candidateShardPath is the managed file wiring the operations of one group.
func candidateShardPath(group string) string {
	return candidateShardPrefix + group + candidateShardSuffix
}

// candidateShardGroup names the group of a shard path. The root factory and
// every other file report false.
func candidateShardGroup(path string) (string, bool) {
	if !strings.HasPrefix(path, candidateShardPrefix) ||
		!strings.HasSuffix(path, candidateShardSuffix) ||
		len(path) <= len(candidateShardPrefix)+len(candidateShardSuffix) {
		return "", false
	}

	group := strings.TrimSuffix(
		strings.TrimPrefix(path, candidateShardPrefix),
		candidateShardSuffix,
	)
	if group == "" || strings.Contains(group, "/") {
		return "", false
	}

	return group, true
}

// isCandidateFactory reports whether path is the root factory or a shard.
// Every factory file is a managed capability owner.
func isCandidateFactory(path string) bool {
	if path == candidateRuntimeFile {
		return true
	}

	_, shard := candidateShardGroup(path)

	return shard
}

// candidateOperationGroups lists the groups that declare operations, sorted.
func candidateOperationGroups(operations []Operation) []string {
	seen := map[string]bool{}
	groups := []string{}

	for _, operation := range operations {
		if !seen[operation.Group] {
			seen[operation.Group] = true

			groups = append(groups, operation.Group)
		}
	}

	sort.Strings(groups)

	return groups
}

// candidateFactoryPaths lists the root factory and the shard of every group.
func candidateFactoryPaths(operations []Operation) []string {
	paths := []string{candidateRuntimeFile}

	for _, group := range candidateOperationGroups(operations) {
		paths = append(paths, candidateShardPath(group))
	}

	return paths
}

// candidateBuilderName is the generated function wiring one group.
func candidateBuilderName(group string) string {
	return "buildCandidate" + symbol(Endpoint{Group: group}) + "Operations"
}

// candidateShards renders one managed file per operation group.
func candidateShards(m Manifest) (map[string][]byte, error) {
	files := map[string][]byte{}

	for _, group := range candidateOperationGroups(m.Operations) {
		source, err := candidateShard(m, group)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", candidateShardPath(group), err)
		}

		files[candidateShardPath(group)] = source
	}

	return files, nil
}

// checkCandidateShard refuses a shard past the line ceiling. The root factory
// holds no per-group wiring, so only shards can outgrow it with one group.
func checkCandidateShard(path string, source []byte) error {
	group, shard := candidateShardGroup(path)
	if !shard {
		return nil
	}

	if lines := bytes.Count(source, []byte("\n")); lines > candidateShardLimit {
		return fmt.Errorf(
			"group %q: factory shard %s has %d lines after formatting, over "+
				"the %d-line limit; move operations of this group into "+
				"another group",
			group,
			path,
			lines,
			candidateShardLimit,
		)
	}

	return nil
}

// candidateShard renders the builder of one group: the same wiring the
// monolithic factory held, over the dependencies the root factory passes in.
func candidateShard(m Manifest, group string) ([]byte, error) {
	resources := map[string]ResourceContract{}
	for _, resource := range m.Resources {
		resources[resource.ID()] = resource
	}

	contracts := map[string]OperationContract{}
	for _, contract := range m.OperationContracts {
		contracts[contract.ID] = contract
	}

	var wiring bytes.Buffer

	for index, operation := range m.Operations {
		if operation.Group != group {
			continue
		}

		switch {
		case operation.Scope == ScopeEachTenant:
			writeEachTenantOperation(&wiring, operation, index)
		case operation.Scope != "":
			if err := writeSystemOperation(
				&wiring,
				m,
				operation,
				index,
			); err != nil {
				return nil, err
			}
		case operation.isMachine():
			writeMachineOperation(&wiring, operation)
		case operation.isAuthored():
			writeAuthoredOperation(&wiring, operation, index)
		default:
			contract := contracts[operation.ID()]
			writeContractOperation(
				&wiring,
				m,
				operation,
				index,
				contract,
				resources[contract.Resource],
			)
		}
	}

	// The wiring is written for the constructor of the monolithic factory;
	// a builder only reports the error.
	body := strings.ReplaceAll(wiring.String(), "return nil, err", "return err")
	prologue := candidateShardPrologue(m, body)

	name := candidateBuilderName(group)

	var source bytes.Buffer

	fmt.Fprintf(
		&source,
		"\n// %s wires the operations of group %s.\nfunc %s(\n"+
			"\tb candidateBuild,\n) error {\n",
		name,
		group,
		name,
	)
	source.WriteString(prologue)
	source.WriteString(body)
	source.WriteString("\n\treturn nil\n}\n")

	return candidateWithImports(m, source.Bytes())
}

// candidateShardPrologue declares exactly the shared dependencies, machines
// and adapters the wiring of one group uses, under the names the wiring
// expects.
func candidateShardPrologue(m Manifest, body string) string {
	used, _ := candidateIdentifiers([]byte(body))

	var extras strings.Builder

	if used["adapters"] {
		extras.WriteString("\tadapters := NewAuthoredAdapters(pool)\n")
	}

	if used["machineVerifier"] {
		extras.WriteString(
			"\tmachineVerifier := machineauth.NewVerifier(pool)\n",
		)
	}

	if used["machineEnroller"] {
		extras.WriteString(
			"\tmachineEnroller := machineauth.NewEnroller(pool)\n",
		)
	}

	for _, resource := range m.Resources {
		machine := "machine" + resource.Group + resource.Name
		if !used[machine] {
			continue
		}

		fmt.Fprintf(
			&extras,
			"\n\t%s, err := %sdomain.New%sMachine()\n"+
				"\tif err != nil {\n\t\treturn err\n\t}\n",
			machine,
			resource.Group,
			resource.Name,
		)
	}

	used, _ = candidateIdentifiers([]byte(body + extras.String()))

	var prologue strings.Builder

	for _, name := range []string{
		"runtime", "pool", "store", "environment", "destinations", "policy",
		"authorizer", "authentication", "memberships",
	} {
		if used[name] {
			fmt.Fprintf(&prologue, "\t%s := b.%s\n", name, name)
		}
	}

	prologue.WriteString(extras.String())

	return prologue.String()
}

// writeContractOperation wires one generated-contract operation: the resource
// policy, the permission gate and the data layer, or the effect delivery.
func writeContractOperation(
	source *bytes.Buffer,
	m Manifest,
	operation Operation,
	index int,
	contract OperationContract,
	resource ResourceContract,
) {
	suffix := fmt.Sprint(index)
	fmt.Fprintf(
		source,
		`
	policy%s, err := %sdata.New%sResourcePolicy(
		pool,
		%s,
	)
	if err != nil {
		return nil, err
	}

	requirement%s, err := authorizer.Require(%s)
	if err != nil {
		return nil, err
	}

	resource%s, err := requirement%s.WithResourcePolicy(
		policy%s,
	)
	if err != nil {
		return nil, err
	}

	gate%s, err := identitygate.New(
		authentication.Manager,
		resource%s,
		memberships,
	)
	if err != nil {
		return nil, err
	}
`,
		suffix,
		resource.Group,
		resource.Name,
		strconv.Quote(operation.ID()),
		suffix,
		strconv.Quote(operation.Permission),
		suffix,
		suffix,
		suffix,
		suffix,
		suffix,
	)

	if contract.Kind == "effect" {
		fmt.Fprintf(
			source,
			`
	data%s, err := %seffects.New%sDelivery(
		pool,
		gate%s,
		destinations[%s],
	)
	if err != nil {
		return nil, err
	}
`,
			suffix,
			resource.Group,
			symbol(operation.Endpoint()),
			suffix,
			strconv.Quote(operation.ID()),
		)
	} else {
		fmt.Fprintf(
			source,
			`
	data%s, err := %sdata.New%sData(
		pool,
		gate%s,
		machine%s,
		store,
		%s,
		environment,
		%s,
	)
	if err != nil {
		return nil, err
	}
`,
			suffix,
			resource.Group,
			resource.Name,
			suffix,
			resource.Group+resource.Name,
			strconv.Quote(m.Project.Name),
			strconv.Quote(operation.ID()),
		)
	}

	fmt.Fprintf(
		source,
		`
	runtime.Operations.%s = %soperations.New%s(
		gate%s,
		machine%s,
		data%s,
	)
`,
		symbol(operation.Endpoint()),
		operation.Group,
		operation.Action,
		suffix,
		resource.Group+resource.Name,
		suffix,
	)
}

// writeAuthoredOperation wires one authored-body operation: its gate with the
// tenant resource policy, and the declared adapters as the logic ports. The
// gate is the only way the authored body runs.
func writeAuthoredOperation(
	source *bytes.Buffer,
	operation Operation,
	index int,
) {
	suffix := fmt.Sprint(index)

	policy := "candidateTenantResource"
	if len(operation.Path) != 0 {
		policy = "candidateTenantResourceID"
	}

	fmt.Fprintf(
		source,
		`
	requirement%[1]s, err := authorizer.Require(%[2]s)
	if err != nil {
		return nil, err
	}

	resource%[1]s, err := requirement%[1]s.WithResourcePolicy(
		%[4]s(%[3]s),
	)
	if err != nil {
		return nil, err
	}

	gate%[1]s, err := identitygate.New(
		authentication.Manager,
		resource%[1]s,
		memberships,
	)
	if err != nil {
		return nil, err
	}
`,
		suffix,
		strconv.Quote(operation.Permission),
		strconv.Quote(operation.Resource),
		policy,
	)

	var ports bytes.Buffer

	for _, id := range operation.Ports {
		if foreignPort(operation.Group, id) {
			fmt.Fprintf(
				&ports,
				"%s: adapters.%sTx, ",
				foreignPortField(id),
				adapterField(Port{ID: id}),
			)

			continue
		}

		fmt.Fprintf(
			&ports,
			"%s: adapters.%s, ",
			modelName(id),
			adapterField(Port{ID: id}),
		)
	}

	for _, id := range operation.Ports {
		if foreignPort(operation.Group, id) {
			ports.WriteString("TxDB: adapters.DB, ")

			break
		}
	}

	fmt.Fprintf(
		source,
		`
	runtime.Operations.%[1]s = %[2]soperations.New%[3]s(
		gate%[4]s,
		%[2]slogic.%[3]sPorts{%[5]s},
	)
`,
		symbol(operation.Endpoint()),
		operation.Group,
		operation.Action,
		suffix,
		ports.String(),
	)
}

// writeMachineOperation wires one machine-authenticated operation: the
// signature verifier and the declared adapters as the logic ports. There is
// no user gate; the verifier is the only way the authored body runs.
func writeMachineOperation(source *bytes.Buffer, operation Operation) {
	var ports bytes.Buffer

	for _, id := range operation.Ports {
		if foreignPort(operation.Group, id) {
			fmt.Fprintf(
				&ports,
				"%s: adapters.%sTx, ",
				foreignPortField(id),
				adapterField(Port{ID: id}),
			)

			continue
		}

		fmt.Fprintf(
			&ports,
			"%s: adapters.%s, ",
			modelName(id),
			adapterField(Port{ID: id}),
		)
	}

	for _, id := range operation.Ports {
		if foreignPort(operation.Group, id) {
			ports.WriteString("TxDB: adapters.DB, ")

			break
		}
	}

	fmt.Fprintf(
		source,
		`
	runtime.Operations.%[1]s = %[2]soperations.New%[3]s(
		machineVerifier,
		%[2]slogic.%[3]sPorts{%[4]s},
	)
`,
		symbol(operation.Endpoint()),
		operation.Group,
		operation.Action,
		ports.String(),
	)
}
