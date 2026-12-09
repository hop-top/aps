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

func newLinkCmd() *cobra.Command {
	var target string

	cmd := &cobra.Command{
		Use:   "link <name> [--target <path>]",
		Short: "Symlink a capability to a target path",
		Long: `Create a symlink at --target pointing back at the capability
stored under $APS_DATA_PATH/capabilities/<name>/. When --target is
omitted, the command consults the smart-pattern registry (see aps
capability patterns list) and, if <name> matches a known tool,
links into that tool's conventional location.

Local write of a single filesystem symlink. Idempotent on the
source/target pair. --dry-run prints the plan (the symlink it would
create) and touches nothing. Use --note to attach an audit reason
that flows to the event bus alongside the mutation.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			if target == "" {
				if pattern, err := capability.GetSmartPattern(name); err == nil {
					target = pattern.ToolName
					noteOut(cmd, dimStyle.Render(fmt.Sprintf(
						"Smart link: %s -> %s", name, pattern.DefaultPath)))
				} else {
					return fmt.Errorf(
						"--target required unless using a Smart Pattern name")
				}
			}

			if _, dest, err := capability.PlanLink(name, target); err != nil {
				return fmt.Errorf("link: %w", err)
			} else if done, err := dryrun.Preview(cmd,
				map[string]any{argName: name, "target": target},
				dryrun.Effect("create", dest, true, "symlink to capability "+name+"; undo by removing the link"),
			); done {
				return dryrun.Wrap(err)
			}

			if err := capability.Link(name, target); err != nil {
				return err
			}
			return docOut(cmd,
				func() (any, error) {
					d, err := loadCapabilityDoc(name)
					d.Linked, d.Target = true, target
					return d, err
				},
				func(w io.Writer) {
					_, _ = fmt.Fprintln(w, successStyle.Render("Linked")+" "+
						boldStyle.Render(name)+" -> "+target)
				})
		},
	}

	cmd.Flags().StringVar(&target, "target", "", "Target path for symlink")
	clinote.AddFlag(cmd) // T-1291

	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	return cmd
}
