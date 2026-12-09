package capability

import (
	"fmt"
	"io"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/dryrun"
	"hop.top/aps/internal/core/capability"
	"hop.top/kit/go/runtime/domain"

	"github.com/spf13/cobra"
	"hop.top/aps/internal/cli/confirmtoken"
	kitcli "hop.top/kit/go/console/cli"
)

func newDeleteCmd() *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a capability",
		Long: `Remove the on-disk capability directory at
$APS_DATA_PATH/capabilities/<name>/ along with any symlinks it
holds. Builtins cannot be deleted — use aps capability disable on a
profile to drop the linkage. If the capability has active links to
external targets the command fails with a conflict error (exit 4)
and removes nothing unless --force is passed, since deleting an
active source leaves dangling symlinks at the targets.

Destructive: the on-disk directory and its symlinks are removed
irreversibly. The destructive-token confirmation flow gates the
apply path; --dry-run prints the plan and removes nothing, without
the token. Idempotent on already-absent records.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			cap, err := capability.LoadCapability(name)
			if err != nil {
				return fmt.Errorf("capability '%s' not found", name)
			}

			if n := len(cap.Links); n > 0 && !force {
				return fmt.Errorf("%w: capability '%s' has %d active links that would break; use --force to delete anyway",
					domain.ErrConflict, name, n)
			}

			if done, err := dryrun.Preview(cmd,
				map[string]any{argName: name, "force": force, "links": len(cap.Links)},
				dryrun.Effect("delete", "capability:"+name, false, "removes "+cap.Path+" and its symlinks"),
			); done {
				return dryrun.Wrap(err)
			}

			if err := capability.Delete(name); err != nil {
				return err
			}
			return docOut(cmd,
				func() (any, error) { return deleteDoc{Name: name, Deleted: true}, nil },
				func(w io.Writer) {
					_, _ = fmt.Fprintln(w, successStyle.Render("Deleted")+" "+
						boldStyle.Render(name))
				})
		},
	}

	cmd.Flags().BoolVar(&force, "force", false, "Skip link warning")
	clinote.AddFlag(cmd) // T-1291

	// T-0654 — capability delete is an irreversible local mutation
	// (removes the on-disk capability + its symlinks); delete-by-name
	// is naturally idempotent.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectDestructiveLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)
	kitcli.SetDestructiveToken(cmd)
	cmd.Long += confirmtoken.Help
	return cmd
}
