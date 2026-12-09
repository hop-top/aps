package workspace

import (
	"fmt"

	"github.com/spf13/cobra"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/prompt"
	kitcli "hop.top/kit/go/console/cli"
)

// NewLeaveCmd creates the "collab leave" command.
func NewLeaveCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "leave [workspace]",
		Short: "Leave a collaboration workspace",
		Long: `Leave a collaboration workspace. Use --force to skip confirmation.

If no workspace is specified, the active workspace is used.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			wsID, err := resolveWorkspace(cmd, args)
			if err != nil {
				return err
			}

			profile, err := resolveProfile(cmd)
			if err != nil {
				return err
			}

			force, _ := cmd.Flags().GetBool("force")

			if !force {
				confirmed, err := prompt.Confirm(
					fmt.Sprintf("Leave workspace '%s'? This removes access to shared context.", wsID), "--force")
				if err != nil {
					return err
				}
				if !confirmed {
					cancelled(cmd, "Cancelled.")
					return nil
				}
			}

			mgr, err := getManager()
			if err != nil {
				return err
			}

			ctx := clinote.WithContext(cmd.Context(), clinote.FromCmd(cmd)) // T-1291
			if err := mgr.Leave(ctx, wsID, profile); err != nil {
				return err
			}

			if done, err := emit(cmd, map[string]string{
				keyWorkspace: wsID,
				keyProfile:   profile,
				keyStatus:    "left",
			}); done || err != nil {
				return err
			}

			fmt.Printf("Left workspace '%s'\n", wsID)

			return nil
		},
	}

	addWorkspaceFlag(cmd)
	addProfileFlag(cmd)
	addForceFlag(cmd)
	addJSONFlag(cmd)
	clinote.AddFlag(cmd) // T-1291

	// T-0648 — removes the current profile from a workspace; leaving an
	// already-left workspace is a no-op (idempotent).
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	// T-0656 — leave drops the caller's membership entry; the result
	// is fully determined by --workspace and --profile.
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "leave drops the caller's membership entry from the workspace; the result is fully determined by --workspace and --profile."); err != nil {
		panic(err)
	}

	return cmd
}
