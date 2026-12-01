package project

import (
	"fmt"
	"strings"
)

// RepinSelection validates a re-pin request against the stored boundary and
// returns the profile to resolve: the stored pins plus a revision for each
// requested library. Only an application already on the candidate profile
// may be re-pinned, and only libraries it already selects by pins.
func RepinSelection(
	current, requested BoundaryProfile,
) (BoundaryProfile, error) {
	if current.Mode != "candidate" {
		return current, fmt.Errorf(
			"--repin needs an application on the candidate profile; " +
				"adopt it with pluto migrate --to candidate first",
		)
	}

	for _, library := range candidateLibraries(requested) {
		if library.source != "" {
			return current, fmt.Errorf(
				"--repin takes revisions only; --candidate-%s-source "+
					"cannot be combined with it",
				strings.TrimPrefix(library.name, "pluto-"),
			)
		}
	}

	if _, err := CandidatePins(current); err != nil {
		return current, err
	}

	selected := current
	count := 0

	for _, library := range candidateLibraries(requested) {
		if library.revision == "" {
			continue
		}

		count++

		short := strings.TrimPrefix(library.name, "pluto-")

		stored := candidateLibraryByName(current, library.name)
		if stored.source != "" {
			return current, fmt.Errorf(
				"candidate %s uses a local source, not pins; edit the "+
					"checkout or switch the app to pins before re-pinning",
				short,
			)
		}

		if !candidateLibraryPinned(current, stored) {
			return current, fmt.Errorf(
				"candidate %s has no pins to move",
				short,
			)
		}

		switch short {
		case "auth":
			selected.AuthRevision = library.revision
		case "rbac":
			selected.RBACRevision = library.revision
		case "core":
			selected.CoreRevision = library.revision
		case "jobs":
			selected.JobsRevision = library.revision
		}
	}

	if count == 0 {
		return current, fmt.Errorf(
			"--repin needs at least one --candidate-<lib>-revision " +
				"(full commit hash)",
		)
	}

	return selected, nil
}

func candidateLibraryByName(
	profile BoundaryProfile,
	name string,
) candidateLibrary {
	for _, library := range candidateLibraries(profile) {
		if library.name == name {
			return library
		}
	}

	return candidateLibrary{}
}
