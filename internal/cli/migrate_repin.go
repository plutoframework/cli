package cli

import (
	"fmt"

	"github.com/plutoframework/cli/internal/migrate"
	"github.com/plutoframework/cli/internal/project"

	"github.com/spf13/cobra"
)

// repinCandidate moves pinned libraries of a candidate-profile application to
// new commits. Every revision is resolved and verified before the plan is
// built, and the plan is complete before anything is written.
func repinCandidate(
	cmd *cobra.Command,
	options Options,
	root string,
	requested project.BoundaryProfile,
	dry bool,
) error {
	_, manifest, err := project.Discover(root)
	if err != nil {
		return err
	}

	selected, err := project.RepinSelection(manifest.Boundary, requested)
	if err != nil {
		return err
	}

	pinned, sums, err := options.pinner(cmd.Context(), selected)
	if err != nil {
		return err
	}

	out := cmd.OutOrStdout()

	changes := migrate.PinChanges(manifest.Boundary.Pins, pinned.Pins)
	if len(changes) == 0 {
		fmt.Fprintln(out, "Pins already match the requested commits; "+
			"nothing to re-pin.")

		return nil
	}

	plan, err := migrate.Repin(root, pinned, sums)
	if err != nil {
		return err
	}

	reportPlan(out, plan)

	fmt.Fprintf(out, "Pins (%d):\n", len(changes))

	for _, change := range changes {
		fmt.Fprintf(out, "  %s %s -> %s\n", change.Module, change.From,
			change.To)
	}

	if dry {
		if err := migrate.WriteDiff(out, plan); err != nil {
			return err
		}

		fmt.Fprintln(out, "Dry run: nothing written.")

		return manualError(plan)
	}

	if plan.Blocked {
		return manualError(plan)
	}

	if err := migrate.Write(plan); err != nil {
		return err
	}

	fmt.Fprintf(out, "Wrote %d changes.\n", len(plan.Paths()))

	checks := verifyMigration(cmd, root, plan)

	if err := manualError(plan); err != nil {
		return err
	}

	return checks
}
