package workspace

import (
	"fmt"

	"github.com/spf13/cobra"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/confirmtoken"
	"hop.top/aps/internal/cli/prompt"
	kitcli "hop.top/kit/go/console/cli"
)

// NewRemoveCmd creates the "collab remove" command.
func NewRemoveCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remove <agent> [workspace]",
		Short: "Remove an agent from the workspace",
		Long: `Remove an agent from a collaboration workspace. Only the workspace owner
can perform this action. Use --force to skip confirmation.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			targetAgent := args[0]

			wsID, err := resolveWorkspace(cmd, args[1:])
			if err != nil {
				return err
			}

			actor, err := resolveProfile(cmd)
			if err != nil {
				return err
			}

			force, _ := cmd.Flags().GetBool("force")

			if !force {
				confirmed, err := prompt.Confirm(
					fmt.Sprintf("Remove agent '%s' from workspace '%s'?", targetAgent, wsID), "--force")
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

			// T-1291 — attach --note to ctx BEFORE the manager call.
			ctx := clinote.WithContext(cmd.Context(), clinote.FromCmd(cmd))
			if err := mgr.Remove(ctx, wsID, targetAgent, actor); err != nil {
				return err
			}

			if done, err := emit(cmd, map[string]string{
				keyWorkspace: wsID,
				"agent":      targetAgent,
				"actor":      actor,
				keyStatus:    "removed",
			}); done || err != nil {
				return err
			}

			fmt.Printf("Removed '%s' from workspace '%s'\n", targetAgent, wsID)

			return nil
		},
	}

	addWorkspaceFlag(cmd)
	addProfileFlag(cmd)
	addForceFlag(cmd)
	addJSONFlag(cmd)
	clinote.AddFlag(cmd) // T-1291

	// T-0654 — irreversibly drops an agent from local workspace state;
	// removing an absent agent is a no-op (idempotent).
	kitcli.SetSideEffect(cmd, kitcli.SideEffectDestructiveLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)
	kitcli.SetDestructiveToken(cmd)
	cmd.Long += confirmtoken.Help
	// T-0656 — destructive-token confirm already gates the apply path;
	// preview would only restate the workspace/profile IDs.
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "remove drops the agent's membership entry from the workspace; the destructive-token confirm flow already gates the apply path, and preview would only restate the workspace and profile IDs."); err != nil {
		panic(err)
	}

	return cmd
}
