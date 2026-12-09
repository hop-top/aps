package adapter

import (
	"fmt"

	"github.com/spf13/cobra"
	"hop.top/aps/internal/cli/confirmtoken"
	kitcli "hop.top/kit/go/console/cli"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/cli/prompt"
	"hop.top/aps/internal/core/multidevice"
)

func newDetachCmd() *cobra.Command {
	var (
		force      bool
		jsonOutput bool
	)

	cmd := &cobra.Command{
		Use:   "detach <device-id>",
		Short: "Detach a device from a workspace",
		Long: `Detach a device from a workspace, removing all access.

This is a destructive operation. The device will lose access to the
workspace and any pending offline queue entries will be discarded.
Use --force to skip confirmation.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			workspaceID := globals.Workspace()
			if workspaceID == "" {
				return fmt.Errorf("--workspace is required")
			}
			return runDetach(args[0], workspaceID, force, wantStructured(jsonOutput))
		},
		ValidArgsFunction: completeDeviceNames,
	}

	// T-0648 — read --workspace from the kit-managed global rather than
	// redeclaring it locally (the local shadowed the global and tripped
	// the local-globals signature check).
	cmd.Flags().BoolVar(&force, "force", false, "Skip confirmation prompt")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Same as --format json (--format wins when both are given)")
	clinote.AddFlag(cmd) // T-1291

	// T-0654 — detach discards any pending offline queue entries for
	// the device (irreversible local mutation per the Long text);
	// repeated detach on an already-detached device is a no-op.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectDestructiveLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)
	kitcli.SetDestructiveToken(cmd)
	cmd.Long += confirmtoken.Help
	// T-0656 — detach drops any pending offline-queue entries for the
	// device; preview would have to enumerate the queue, which is
	// effectively the same disk read that detach itself performs.
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "detach discards the device's offline-queue entries irreversibly; the destructive-token confirm flow already gates the apply path, and preview would only restate the device argument."); err != nil {
		panic(err)
	}
	return cmd
}

func runDetach(deviceID, workspaceID string, force, jsonOut bool) error {
	mgr := multidevice.NewManager()

	// Check the link exists and show status before confirming.
	link, err := mgr.GetDeviceLink(workspaceID, deviceID)
	if err != nil {
		return fmt.Errorf("device '%s' is not attached to workspace '%s'",
			deviceID, workspaceID)
	}

	if !force {
		nw := noteWriter(jsonOut)
		_, _ = fmt.Fprintf(nw, "  Device:    %s\n", boldStyle.Render(deviceID))
		_, _ = fmt.Fprintf(nw, "  Workspace: %s\n", boldStyle.Render(workspaceID))
		_, _ = fmt.Fprintf(nw, "  Role:      %s\n", string(link.Permissions.Role))
		_, _ = fmt.Fprintf(nw, "  Status:    %s\n\n", string(link.Status))

		confirmed, err := prompt.Confirm("Detach this device?", "--force")
		if err != nil {
			return err
		}
		if !confirmed {
			_, _ = fmt.Fprintln(nw, "  Cancelled.")
			if jsonOut {
				return emitDoc(map[string]string{
					keyDeviceID:    deviceID,
					keyWorkspaceID: workspaceID,
					keyStatus:      "cancelled",
				})
			}
			return nil
		}
	}

	if err := mgr.DetachDevice(workspaceID, deviceID); err != nil {
		return err
	}

	if jsonOut {
		return emitDoc(map[string]string{
			keyDeviceID:    deviceID,
			keyWorkspaceID: workspaceID,
			keyStatus:      "detached",
		})
	}

	fmt.Printf("%s Detached %s from %s\n",
		successStyle.Render("OK"),
		boldStyle.Render(deviceID),
		boldStyle.Render(workspaceID))

	return nil
}
