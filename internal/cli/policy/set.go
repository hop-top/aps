package policy

import (
	"fmt"
	"io"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/dryrun"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core/multidevice"
	kitcli "hop.top/kit/go/console/cli"

	"github.com/spf13/cobra"
)

func newSetCmd() *cobra.Command {
	var (
		mode        string
		addAllow    []string
		removeAllow []string
		addDeny     []string
		removeDeny  []string
		jsonOutput  bool
	)

	cmd := &cobra.Command{
		Use:   "set",
		Short: "Set workspace access policy",
		Long: `Set the access control mode for a workspace.

Modes:
  allow-all   All linked devices have access (default)
  allow-list  Only specified devices have access
  deny-list   All devices except specified ones have access

Use --add-allow / --remove-allow to manage the allow list.
Use --add-deny / --remove-deny to manage the deny list.
--dry-run prints the resulting policy as a plan and saves nothing.

Workspace is supplied via the tool-level --workspace global:
  aps --workspace <id> policy set --mode allow-list`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// T-0648 — read --workspace from the tool-level global.
			workspaceID := globals.Workspace()
			if workspaceID == "" {
				return fmt.Errorf("--workspace is required")
			}
			return runPolicySet(
				cmd, cmd.OutOrStdout(), cmd.ErrOrStderr(), docFormat(cmd, jsonOutput),
				workspaceID, mode,
				addAllow, removeAllow,
				addDeny, removeDeny,
			)
		},
	}

	cmd.Flags().StringVar(&mode, "mode", "",
		"Policy mode: allow-all, allow-list, deny-list")
	cmd.Flags().StringSliceVar(&addAllow, "add-allow", nil,
		"Add devices to allow list")
	cmd.Flags().StringSliceVar(&removeAllow, "remove-allow", nil,
		"Remove devices from allow list")
	cmd.Flags().StringSliceVar(&addDeny, "add-deny", nil,
		"Add devices to deny list")
	cmd.Flags().StringSliceVar(&removeDeny, "remove-deny", nil,
		"Remove devices from deny list")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "JSON output")
	clinote.AddFlag(cmd) // T-1291

	// T-0648 — kit/cli signature annotations.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

func runPolicySet(
	cmd *cobra.Command,
	w, errW io.Writer, format string,
	workspaceID, mode string,
	addAllow, removeAllow, addDeny, removeDeny []string,
) error {
	// Notes go to stderr under a structured format so stdout holds only
	// the document.
	note := w
	if format != "" {
		note = errW
	}
	policy, err := multidevice.LoadPolicy(workspaceID)
	if err != nil {
		return err
	}

	if mode != "" {
		policyMode := multidevice.PolicyMode(mode)
		switch policyMode {
		case multidevice.PolicyAllowAll,
			multidevice.PolicyAllowList,
			multidevice.PolicyDenyList:
			policy.Mode = policyMode
		default:
			return fmt.Errorf(
				"invalid mode '%s': must be allow-all, allow-list, or deny-list",
				mode)
		}
	}

	// Update allow list.
	for _, dev := range addAllow {
		if !contains(policy.AllowDevices, dev) {
			policy.AllowDevices = append(policy.AllowDevices, dev)
		}
	}
	for _, dev := range removeAllow {
		policy.AllowDevices = removeItem(policy.AllowDevices, dev)
	}

	// Update deny list.
	for _, dev := range addDeny {
		if !contains(policy.DenyDevices, dev) {
			policy.DenyDevices = append(policy.DenyDevices, dev)
		}
	}
	for _, dev := range removeDeny {
		policy.DenyDevices = removeItem(policy.DenyDevices, dev)
	}

	// Warn about allow-list with no devices.
	if policy.Mode == multidevice.PolicyAllowList &&
		len(policy.AllowDevices) == 0 {
		_, _ = fmt.Fprintf(note, "%s allow-list mode with no allowed devices. "+
			"No device will have access.\n",
			warnStyle.Render("Warning:"))
		_, _ = fmt.Fprintln(note, dimStyle.Render("  Add devices with --add-allow <device-id>"))
		_, _ = fmt.Fprintln(note)
	}

	// Show affected devices.
	mgr := multidevice.NewManager()
	links, _ := mgr.ListDeviceLinks(workspaceID)
	if len(links) > 0 && mode != "" {
		_, _ = fmt.Fprintf(note, "  %d devices linked to this workspace.\n", len(links))
		_, _ = fmt.Fprintf(note, "  New policy mode: %s\n\n", policyModeBadge(mode))
	}

	if done, err := dryrun.Preview(cmd,
		map[string]any{
			"workspace":     workspaceID,
			"mode":          string(policy.Mode),
			"allow_devices": nonNil(policy.AllowDevices),
			"deny_devices":  nonNil(policy.DenyDevices),
		},
		dryrun.Effect("update", "policy:"+workspaceID, true, "set mode "+string(policy.Mode)),
	); done {
		return dryrun.Wrap(err)
	}

	if err := multidevice.SavePolicy(workspaceID, policy); err != nil {
		return err
	}

	if format != "" {
		return renderDoc(w, format, policyDoc{
			WorkspaceID:  policy.WorkspaceID,
			Mode:         string(policy.Mode),
			AllowDevices: nonNil(policy.AllowDevices),
			DenyDevices:  nonNil(policy.DenyDevices),
		})
	}

	_, _ = fmt.Fprintf(w, "%s Policy updated for workspace '%s'\n",
		successStyle.Render("OK"), workspaceID)
	_, _ = fmt.Fprintf(w, "  Mode: %s\n", policyModeBadge(string(policy.Mode)))

	if len(policy.AllowDevices) > 0 {
		_, _ = fmt.Fprintf(w, "  Allow: %v\n", policy.AllowDevices)
	}
	if len(policy.DenyDevices) > 0 {
		_, _ = fmt.Fprintf(w, "  Deny:  %v\n", policy.DenyDevices)
	}

	return nil
}

func contains(ss []string, s string) bool {
	for _, v := range ss {
		if v == s {
			return true
		}
	}
	return false
}

func removeItem(ss []string, s string) []string {
	var result []string
	for _, v := range ss {
		if v != s {
			result = append(result, v)
		}
	}
	return result
}
