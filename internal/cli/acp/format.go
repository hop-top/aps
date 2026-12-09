package acp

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

// renderDoc writes v as one json/yaml document.
func renderDoc(w io.Writer, format string, v any) error {
	if err := output.Render(w, format, v); err != nil {
		return fmt.Errorf("render acp: %w", err)
	}
	return nil
}

type toggleDoc struct {
	Profile    string `json:"profile"     yaml:"profile"`
	Enabled    bool   `json:"enabled"     yaml:"enabled"`
	Transport  string `json:"transport"   yaml:"transport"`
	ListenAddr string `json:"listen_addr" yaml:"listen_addr"`
	Port       int    `json:"port"        yaml:"port"`
}
