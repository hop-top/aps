package capability

import (
	"fmt"
	"io"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/dryrun"
	"hop.top/aps/internal/core/capability"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
)

func newAdoptCmd() *cobra.Command {
	var name string

	cmd := &cobra.Command{
		Use:   "adopt <path> --name <name>",
		Short: "Adopt an existing file/dir (move to APS + symlink back)",
		Long: `Bring an existing file or directory under aps management by
moving it into $APS_DATA_PATH/capabilities/<name>/ and dropping a
symlink at the original <path> that points back to the new home.
The original location keeps working because the symlink remains
valid, while the canonical copy lives under aps and can be linked
into other profiles or hosts.

Mints a new local record. Not idempotent — re-running with the same
path after adoption either fails or shadows the prior record. Pair
with aps capability link to add more symlinks elsewhere, or aps
capability delete to undo. --dry-run prints the plan (the move, the
symlink back and the new record) and touches nothing.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if name == "" {
				return fmt.Errorf("--name is required")
			}
			absTarget, dest, err := capability.PlanAdopt(args[0], name)
			if err != nil {
				return fmt.Errorf("adopt: %w", err)
			}
			if done, err := dryrun.Preview(cmd,
				map[string]any{"path": args[0], argName: name},
				dryrun.Effect("move", absTarget, true, "into "+dest),
				dryrun.Effect("create", absTarget, true, "symlink back to the moved path"),
				dryrun.Effect("create", "capability:"+name, true, "undo with: aps capability delete "+name+" --force"),
			); done {
				return dryrun.Wrap(err)
			}
			if err := capability.Adopt(args[0], name); err != nil {
				return fmt.Errorf("adopt: %w", err)
			}
			return docOut(cmd,
				func() (any, error) {
					d, err := loadCapabilityDoc(name)
					d.Adopted = true
					return d, err
				},
				func(w io.Writer) {
					_, _ = fmt.Fprintln(w, successStyle.Render("Adopted")+" "+
						args[0]+" as "+boldStyle.Render(name))
				})
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Name of capability")
	clinote.AddFlag(cmd) // T-1291

	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyNo)
	return cmd
}
