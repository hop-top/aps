package policy

import (
	"fmt"
	"io"

	"hop.top/aps/internal/cli/listing"
	"hop.top/aps/internal/core/multidevice"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"

	"github.com/spf13/cobra"
)

// policyRow is the table row shape for `aps policy list`. T-0456 —
// moved off hand-rolled tabwriter so styled tables activate on a TTY.
// Settings ("Mode", "Allowed Devices", "Denied Devices") are emitted
// as separate rows so per-device entries align in the same table.
type policyRow struct {
	Setting string `table:"SETTING,priority=10" json:"setting" yaml:"setting"`
	Value   string `table:"VALUE,priority=9"    json:"value"   yaml:"value"`
}

func newListCmd() *cobra.Command {
	var jsonOutput bool

	cmd := &cobra.Command{
		Use:     "list <workspace-id>",
		Aliases: []string{"ls"},
		Short:   "List workspace policies",
		Long: `List the multidevice policy attached to the given workspace.

Reads the policy via multidevice.LoadPolicy(workspace-id) and renders the
mode plus per-device allow/deny rows as a styled table on a TTY. --json
emits the policy as one document (workspace_id, mode, allow_devices,
deny_devices); --format json|yaml does the same. Read-only: no
state mutation, no network calls. Missing or unparseable policies return
the underlying error rather than an empty table.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPolicyList(cmd.OutOrStdout(), args[0], docFormat(cmd, jsonOutput))
		},
	}

	cmd.Flags().BoolVar(&jsonOutput, "json", false, "JSON output")

	// T-0648 — kit/cli signature annotations.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

func runPolicyList(w io.Writer, workspaceID, format string) error {
	policy, err := multidevice.LoadPolicy(workspaceID)
	if err != nil {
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

	_, _ = fmt.Fprintf(w, "%s\n\n",
		headerStyle.Render(fmt.Sprintf("Policies: %s", workspaceID)))

	rows := []policyRow{
		{Setting: "Mode", Value: policyModeBadge(string(policy.Mode))},
	}

	if len(policy.AllowDevices) > 0 {
		for i, dev := range policy.AllowDevices {
			setting := ""
			if i == 0 {
				setting = "Allowed Devices"
			}
			rows = append(rows, policyRow{Setting: setting, Value: dev})
		}
	}

	if len(policy.DenyDevices) > 0 {
		for i, dev := range policy.DenyDevices {
			setting := ""
			if i == 0 {
				setting = "Denied Devices"
			}
			rows = append(rows, policyRow{Setting: setting, Value: dev})
		}
	}

	return listing.RenderList(w, output.Table, rows)
}

func policyModeBadge(mode string) string {
	switch mode {
	case "allow-all":
		return successStyle.Render("allow-all")
	case "allow-list":
		return warnStyle.Render("allow-list")
	case "deny-list":
		return warnStyle.Render("deny-list")
	default:
		return dimStyle.Render(mode)
	}
}
