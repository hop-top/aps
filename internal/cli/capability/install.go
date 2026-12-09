package capability

import (
	"fmt"
	"io"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/dryrun"
	"hop.top/aps/internal/core/capability"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/progress"
)

const installPhase = "install"

func newInstallCmd() *cobra.Command {
	var name string

	cmd := &cobra.Command{
		Use:   "install <source> --name <name>",
		Short: "Install a capability from a source directory or URL",
		Long: `Copy a capability bundle from the <source> argument into the
user capability tree at $APS_DATA_PATH/capabilities/<name>/. The
source may be a local directory or a URL the underlying installer
recognises; the destination directory name comes from --name. After
copy, the capability is discoverable by aps capability list with
source=external and can be linked into a profile via aps capability
enable <profile> <name>.

Mints a new local record. Each invocation copies into the destination
under --name (not idempotent). --dry-run prints the plan (the
destination and the copy) and installs nothing.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if name == "" {
				return fmt.Errorf("--name is required")
			}
			dest, err := capability.PlanInstall(name)
			if err != nil {
				return fmt.Errorf("install: %w", err)
			}
			if done, err := dryrun.Preview(cmd,
				map[string]any{argName: name, "source": args[0]},
				dryrun.Effect("create", "capability:"+name, true, "copy "+args[0]+" to "+dest+"; undo with: aps capability delete "+name),
			); done {
				return dryrun.Wrap(err)
			}
			ctx := cmd.Context()
			r := progress.FromContext(ctx)
			r.Emit(ctx, progress.Event{Phase: installPhase, Item: name})
			if err := capability.Install(name, args[0]); err != nil {
				okFalse := false
				r.Emit(ctx, progress.Event{Phase: installPhase, Item: name, OK: &okFalse})
				return err
			}
			okTrue := true
			r.Emit(ctx, progress.Event{Phase: installPhase, Item: name, OK: &okTrue})
			return docOut(cmd,
				func() (any, error) {
					d, err := loadCapabilityDoc(name)
					d.Installed = true
					return d, err
				},
				func(w io.Writer) {
					_, _ = fmt.Fprintln(w, successStyle.Render("Installed")+" "+
						boldStyle.Render(name))
				})
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Name of the capability")
	clinote.AddFlag(cmd) // T-1291

	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyNo)
	return cmd
}
