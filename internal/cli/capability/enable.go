package capability

import (
	"fmt"
	"io"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/dryrun"
	"hop.top/aps/internal/core"
	"hop.top/aps/internal/core/capability"
	"hop.top/aps/internal/styles"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/runtime/domain"
)

func newEnableCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "enable <profile> <capability>",
		Short: "Enable a capability on a profile",
		Long: `Add <capability> to the capabilities list of the named profile at
$APS_DATA_PATH/profiles/<profile>/. The capability must already
exist as a builtin or be installed under $APS_DATA_PATH/capabilities/;
the profile must exist as well. Already-enabled pairings are a no-op
that prints a dim notice and leaves the manifest untouched.

Local write to the profile manifest only; pair with aps capability
disable to undo. Idempotent on the pair. --dry-run prints the plan
and leaves the manifest untouched. Use --note to attach an audit reason that flows to the
event bus alongside the mutation.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			profileID, capName := args[0], args[1]

			if !capability.Exists(capName) {
				return fmt.Errorf("capability '%s' does not exist", capName)
			}

			profile, err := core.LoadProfile(profileID)
			if err != nil {
				return fmt.Errorf("%w: profile '%s'", domain.ErrNotFound, profileID)
			}

			already := core.ProfileHasCapability(profile, capName)
			plan := kitcli.Plan{Args: map[string]any{"profile": profileID, "capability": capName}}
			if already {
				plan.Warnings = []string{"'" + capName + "' already enabled on '" + profileID + "'; nothing to change"}
			} else {
				plan.Effects = []kitcli.Effect{dryrun.Effect("update", "profile:"+profileID, true,
					"add capability "+capName+"; undo with: aps capability disable "+profileID+" "+capName)}
			}
			if done, err := dryrun.PreviewWith(cmd, plan); done {
				return dryrun.Wrap(err)
			}

			if already {
				return docOut(cmd,
					func() (any, error) {
						return pairDoc{Profile: profileID, Capability: capName, Enabled: true}, nil
					},
					func(w io.Writer) {
						_, _ = fmt.Fprintln(w, dimStyle.Render(fmt.Sprintf(
							"'%s' already enabled on '%s'", capName, profileID)))
					})
			}

			// T-1291 — attach --note before the cap-add mutation.
			ctx := clinote.WithContext(cmd.Context(), clinote.FromCmd(cmd))
			if err := core.AddCapabilityToProfileWithContext(ctx, profileID, capName); err != nil {
				return err
			}

			return docOut(cmd,
				func() (any, error) {
					return pairDoc{Profile: profileID, Capability: capName, Enabled: true, Changed: true}, nil
				},
				func(w io.Writer) {
					_, _ = fmt.Fprintln(w, styles.StatusDot(true)+" "+
						successStyle.Render("Enabled")+" "+
						boldStyle.Render(capName)+" on "+profileID)
				})
		},
	}
	clinote.AddFlag(cmd) // T-1291
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	return cmd
}

func newDisableCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "disable <profile> <capability>",
		Short: "Disable a capability on a profile",
		Long: `Drop <capability> from the capabilities list of the named
profile at $APS_DATA_PATH/profiles/<profile>/. Removes only the
profile-level linkage — the underlying capability record under
$APS_DATA_PATH/capabilities/<name>/ is left intact and remains
available to other profiles. Not-enabled pairings are a no-op
that prints a dim notice.

Local write to the profile manifest only; pair with aps capability
enable to restore. Idempotent on the pair. --dry-run prints the plan
and leaves the manifest untouched. Use --note to attach an audit reason that flows to the
event bus alongside the mutation.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			profileID, capName := args[0], args[1]

			profile, err := core.LoadProfile(profileID)
			if err != nil {
				return fmt.Errorf("%w: profile '%s'", domain.ErrNotFound, profileID)
			}

			enabled := core.ProfileHasCapability(profile, capName)
			plan := kitcli.Plan{Args: map[string]any{"profile": profileID, "capability": capName}}
			if enabled {
				plan.Effects = []kitcli.Effect{dryrun.Effect("update", "profile:"+profileID, true,
					"remove capability "+capName+"; undo with: aps capability enable "+profileID+" "+capName)}
			} else {
				plan.Warnings = []string{"'" + capName + "' not enabled on '" + profileID + "'; nothing to change"}
			}
			if done, err := dryrun.PreviewWith(cmd, plan); done {
				return dryrun.Wrap(err)
			}

			if !enabled {
				return docOut(cmd,
					func() (any, error) {
						return pairDoc{Profile: profileID, Capability: capName}, nil
					},
					func(w io.Writer) {
						_, _ = fmt.Fprintln(w, dimStyle.Render(fmt.Sprintf(
							"'%s' not enabled on '%s'", capName, profileID)))
					})
			}

			// T-1291 — attach --note before the cap-remove mutation.
			ctx := clinote.WithContext(cmd.Context(), clinote.FromCmd(cmd))
			if err := core.RemoveCapabilityFromProfileWithContext(
				ctx, profileID, capName); err != nil {
				return err
			}

			return docOut(cmd,
				func() (any, error) {
					return pairDoc{Profile: profileID, Capability: capName, Changed: true}, nil
				},
				func(w io.Writer) {
					_, _ = fmt.Fprintln(w, styles.StatusDot(false)+" "+
						successStyle.Render("Disabled")+" "+
						boldStyle.Render(capName)+" on "+profileID)
				})
		},
	}
	clinote.AddFlag(cmd) // T-1291
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	return cmd
}
