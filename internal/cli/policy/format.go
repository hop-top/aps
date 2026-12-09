package policy

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/aps/internal/cli/globals"
	"hop.top/kit/go/console/output"
)

// docFormat resolves the structured document format for a command: the
// --format flag when given, else the global; the legacy --json flag
// forces json unless yaml was asked for. Empty means human output.
func docFormat(cmd *cobra.Command, jsonFlag bool) string {
	f, _ := cmd.Flags().GetString("format")
	if f == "" {
		f = globals.Format()
	}
	f = strings.ToLower(f)
	if f == output.JSON || f == output.YAML {
		return f
	}
	if jsonFlag {
		return output.JSON
	}
	return ""
}

// renderDoc writes v as one json/yaml document.
func renderDoc(w io.Writer, format string, v any) error {
	if err := output.Render(w, format, v); err != nil {
		return fmt.Errorf("render policy: %w", err)
	}
	return nil
}

// policyDoc is the structured shape of a workspace policy. Lists are
// always present; an empty list renders as [].
type policyDoc struct {
	WorkspaceID  string   `json:"workspace_id"  yaml:"workspace_id"`
	Mode         string   `json:"mode"          yaml:"mode"`
	AllowDevices []string `json:"allow_devices" yaml:"allow_devices"`
	DenyDevices  []string `json:"deny_devices"  yaml:"deny_devices"`
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// trustDoc is the structured shape of a profile trust policy.
type trustDoc struct {
	Profile         string   `json:"profile"          yaml:"profile"`
	Configured      bool     `json:"configured"       yaml:"configured"`
	RequireIdentity bool     `json:"require_identity" yaml:"require_identity"`
	AllowedIssuers  []string `json:"allowed_issuers"  yaml:"allowed_issuers"`
}
