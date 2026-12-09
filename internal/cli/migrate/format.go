package migrate

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/cli/globals"
)

// docFormat returns json or yaml when the command asked for a structured
// document (--format flag, else the global), and "" for the human view.
func docFormat(cmd *cobra.Command) string {
	f, _ := cmd.Flags().GetString("format")
	if f == "" {
		f = globals.Format()
	}
	f = strings.ToLower(f)
	if f == output.JSON || f == output.YAML {
		return f
	}
	return ""
}

func renderDoc(w io.Writer, format string, v any) error {
	if err := output.Render(w, format, v); err != nil {
		return fmt.Errorf("render migrate: %w", err)
	}
	return nil
}

// messengerReport is the structured form of a messenger in the report of
// `aps migrate messengers`: the dry-run plan, or the outcome of the run.
type messengerReport struct {
	Messenger string `json:"messenger"       yaml:"messenger"`
	Type      string `json:"type"            yaml:"type"`
	Scope     string `json:"scope"           yaml:"scope"`
	Action    string `json:"action"          yaml:"action"`
	Error     string `json:"error,omitempty" yaml:"error,omitempty"`
}

func newMessengerReport(m messengerMigrate, action, errText string) messengerReport {
	scope := m.Scope
	if m.ProfileID != "" {
		scope = fmt.Sprintf("profile (%s)", m.ProfileID)
	}
	return messengerReport{Messenger: m.Name, Type: m.Type, Scope: scope, Action: action, Error: errText}
}
