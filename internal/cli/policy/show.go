package policy

import (
	"fmt"
	"io"

	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core/multidevice"
	"hop.top/aps/internal/styles"
	kitcli "hop.top/kit/go/console/cli"

	"github.com/spf13/cobra"
)

func newShowCmd() *cobra.Command {
	var jsonOutput bool

	cmd := &cobra.Command{
		Use:   "show",
		Short: "Show effective workspace policy",
		Long: `Show the effective access policy for a workspace, including
the mode and device lists.

Workspace is supplied via the tool-level --workspace global:
  aps --workspace <id> policy show`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// T-0648 — read --workspace from the tool-level global rather
			// than redefining a leaf-local --workspace flag (shadows the
			// kit/cli persistent global declared in root.go).
			workspaceID := globals.Workspace()
			if workspaceID == "" {
				return fmt.Errorf("--workspace is required")
			}
			return runPolicyShow(cmd.OutOrStdout(), workspaceID, docFormat(cmd, jsonOutput))
		},
	}

	cmd.Flags().BoolVar(&jsonOutput, "json", false, "JSON output")

	// T-0648 — kit/cli signature annotations.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

func runPolicyShow(w io.Writer, workspaceID, format string) error {
	policy, err := multidevice.LoadPolicy(workspaceID)
	if err != nil {
		return err
	}

	mgr := multidevice.NewManager()
	links, _ := mgr.ListDeviceLinks(workspaceID)

	if format != "" {
		return renderDoc(w, format, struct {
			Policy        policyDoc `json:"policy"         yaml:"policy"`
			LinkedDevices int       `json:"linked_devices" yaml:"linked_devices"`
		}{
			Policy: policyDoc{
				WorkspaceID:  policy.WorkspaceID,
				Mode:         string(policy.Mode),
				AllowDevices: nonNil(policy.AllowDevices),
				DenyDevices:  nonNil(policy.DenyDevices),
			},
			LinkedDevices: len(links),
		})
	}

	_, _ = fmt.Fprintf(w, "%s\n\n",
		headerStyle.Render(fmt.Sprintf("Policy: %s", workspaceID)))

	_, _ = fmt.Fprintf(w, "  Mode:            %s\n", policyModeBadge(string(policy.Mode)))
	_, _ = fmt.Fprintf(w, "  Linked Devices:  %d\n", len(links))

	switch policy.Mode {
	case multidevice.PolicyAllowAll:
		_, _ = fmt.Fprintln(w)
		_, _ = fmt.Fprintln(w, dimStyle.Render(
			"  All linked devices have full access based on their roles."))

	case multidevice.PolicyAllowList:
		_, _ = fmt.Fprintln(w)
		if len(policy.AllowDevices) > 0 {
			_, _ = fmt.Fprintln(w, boldStyle.Render("  Allowed Devices:"))
			for _, dev := range policy.AllowDevices {
				accessDot := styles.PresenceDot("online")
				_, _ = fmt.Fprintf(w, "    %s %s\n", accessDot, dev)
			}
		} else {
			_, _ = fmt.Fprintln(w, warnStyle.Render(
				"  No devices in allow list. All access is blocked."))
		}

		// Show devices that are linked but not in allow list.
		if len(links) > 0 {
			blocked := 0
			for _, link := range links {
				if !contains(policy.AllowDevices, link.DeviceID) {
					blocked++
				}
			}
			if blocked > 0 {
				_, _ = fmt.Fprintf(w, "\n  %s %d linked devices are blocked by this policy.\n",
					warnStyle.Render("Note:"), blocked)
			}
		}

	case multidevice.PolicyDenyList:
		_, _ = fmt.Fprintln(w)
		if len(policy.DenyDevices) > 0 {
			_, _ = fmt.Fprintln(w, boldStyle.Render("  Denied Devices:"))
			for _, dev := range policy.DenyDevices {
				accessDot := styles.PresenceDot("offline")
				_, _ = fmt.Fprintf(w, "    %s %s\n", accessDot, dev)
			}
		} else {
			_, _ = fmt.Fprintln(w, dimStyle.Render(
				"  No devices in deny list. All linked devices have access."))
		}
	}

	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, dimStyle.Render("  Change policy mode:"))
	_, _ = fmt.Fprintf(w, dimStyle.Render(
		"    aps policy set --workspace %s --mode <mode>")+"\n", workspaceID)

	return nil
}
