package migrate

import (
	"fmt"
	"sort"
	"strings"

	"github.com/plutoframework/cli/internal/project"

	"github.com/pelletier/go-toml/v2"
)

// Repin plans moving pinned candidate libraries of an application already on
// the candidate profile to the verified pins in pinned (the stored profile
// with the requested libraries re-resolved) and their checksums in sums.
// pluto.toml pins, go.mod requirements and go.sum change together, then the
// managed files are regenerated; hand-edited managed files block the plan.
// Nothing is written; Write applies the plan.
func Repin(root string, pinned project.BoundaryProfile, sums []byte) (
	*Plan,
	error,
) {
	root, manifest, err := project.Discover(root)
	if err != nil {
		return nil, err
	}

	if manifest.Boundary.Mode != ProfileCandidate ||
		pinned.Mode != ProfileCandidate {
		return nil, fmt.Errorf(
			"re-pinning needs the candidate profile; use pluto migrate " +
				"--to candidate",
		)
	}

	if _, err := project.CandidatePins(pinned); err != nil {
		return nil, err
	}

	state := State{Schema: manifest.SchemaVersion, Profile: ProfileCandidate}
	plan := &Plan{
		From:     state,
		To:       state,
		Root:     root,
		Writes:   map[string][]byte{},
		Deletes:  map[string]bool{},
		Original: map[string][]byte{},
		Manifest: manifest,
		Title:    "Re-pinning candidate libraries",
	}

	lock, _, err := project.ReadLock(root)
	if err != nil {
		return nil, err
	}

	next := manifest
	next.Boundary = pinned

	if err := next.Validate(); err != nil {
		return nil, fmt.Errorf("re-pinned manifest is invalid: %w", err)
	}

	workspace := &Workspace{
		Root:          root,
		Manifest:      next,
		Options:       Options{Sources: pinned, Sums: sums},
		plan:          plan,
		lock:          lock,
		pristineTests: map[string]bool{},
	}

	if err := repinManifest(workspace, pinned); err != nil {
		return nil, err
	}

	if err := repinModules(workspace, manifest.Boundary, next); err != nil {
		return nil, err
	}

	managed, err := project.Managed(next)
	if err != nil {
		return nil, err
	}

	if err := regenerateManaged(workspace, managed); err != nil {
		return nil, err
	}

	if err := retireLegacyFactory(workspace); err != nil {
		return nil, err
	}

	if err := refreshDocuments(workspace, next); err != nil {
		return nil, err
	}

	if err := proposeRequired(workspace, next); err != nil {
		return nil, err
	}

	plan.Manifest = next
	plan.Blocked = len(plan.Manual) > 0

	if len(plan.Paths()) > 0 {
		plan.Tidy = true
	}

	if !plan.Blocked {
		if err := recordLock(workspace); err != nil {
			return nil, err
		}
	}

	sortItems(plan.Manual)
	sortItems(plan.Notes)

	return plan, nil
}

// repinManifest replaces only the boundary of the stored declarations, so
// endpoint metadata keeps its stored form.
func repinManifest(w *Workspace, pinned project.BoundaryProfile) error {
	raw, _, err := w.Read("pluto.toml")
	if err != nil {
		return err
	}

	var stored project.Manifest
	if err := toml.Unmarshal(raw, &stored); err != nil {
		return fmt.Errorf("pluto.toml: %w", err)
	}

	stored.Boundary = pinned

	encoded, err := project.Encode(stored)
	if err != nil {
		return err
	}

	return w.Write("pluto.toml", encoded)
}

// repinModules moves go.mod requirements to the new pins and swaps the
// checksums of replaced versions for the verified ones.
func repinModules(
	w *Workspace,
	old project.BoundaryProfile,
	next project.Manifest,
) error {
	current, exists, err := w.Read("go.mod")
	if err != nil {
		return err
	}

	if !exists {
		return fmt.Errorf("go.mod not found")
	}

	updated, err := project.AdoptBoundaryModules(
		next.Boundary,
		len(next.Agents) > 0,
		current,
	)
	if err != nil {
		return err
	}

	if err := w.Write("go.mod", updated); err != nil {
		return err
	}

	sums, _, err := w.Read("go.sum")
	if err != nil {
		return err
	}

	sums = dropReplacedSums(sums, old.Pins, next.Boundary.Pins)

	return w.Write("go.sum", project.MergeSums(sums, w.Options.Sums))
}

// dropReplacedSums removes go.sum lines of pinned versions that were
// replaced; go mod tidy restores any the build graph still needs.
func dropReplacedSums(sums []byte, old, next map[string]string) []byte {
	var kept strings.Builder

	for _, line := range strings.SplitAfter(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 {
			version := strings.TrimSuffix(fields[1], "/go.mod")
			if old[fields[0]] == version && next[fields[0]] != version {
				continue
			}
		}

		kept.WriteString(line)
	}

	return []byte(kept.String())
}

// PinChange is one module whose pin moves.
type PinChange struct {
	Module string
	From   string
	To     string
}

// PinChanges lists modules whose pinned version differs, in sorted order.
func PinChanges(old, next map[string]string) []PinChange {
	changes := []PinChange{}

	for module, version := range next {
		if old[module] != version {
			changes = append(
				changes,
				PinChange{Module: module, From: old[module], To: version},
			)
		}
	}

	sort.Slice(changes, func(i, j int) bool {
		return changes[i].Module < changes[j].Module
	})

	return changes
}
