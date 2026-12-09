package identity

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/aps/internal/cli/globals"
	"hop.top/kit/go/console/output"
)

// docFormat returns json or yaml when the command asked for a structured
// document (--format flag, else the global), and "" for human output.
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
		return fmt.Errorf("render identity: %w", err)
	}
	return nil
}

// plain re-shapes v through its json tags so yaml output carries the
// same field names as json. nil stays nil.
func plain(v any) any {
	if v == nil {
		return nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil
	}
	return out
}

type initDoc struct {
	Profile string `json:"profile"  yaml:"profile"`
	DID     string `json:"did"      yaml:"did"`
	KeyPath string `json:"key_path" yaml:"key_path"`
}

type showDoc struct {
	Profile     string   `json:"profile"      yaml:"profile"`
	DID         string   `json:"did"          yaml:"did"`
	KeyPath     string   `json:"key_path"     yaml:"key_path"`
	Badges      []string `json:"badges"       yaml:"badges"`
	DIDDocument any      `json:"did_document" yaml:"did_document"`
}

type verifyDoc struct {
	DID         string `json:"did"          yaml:"did"`
	Resolved    bool   `json:"resolved"     yaml:"resolved"`
	DIDDocument any    `json:"did_document" yaml:"did_document"`
}

type badgeIssueDoc struct {
	Profile    string `json:"profile"    yaml:"profile"`
	Capability string `json:"capability" yaml:"capability"`
	Issuer     string `json:"issuer"     yaml:"issuer"`
	BadgePath  string `json:"badge_path" yaml:"badge_path"`
}

type badgeVerifyDoc struct {
	Badge      string `json:"badge"      yaml:"badge"`
	Valid      bool   `json:"valid"      yaml:"valid"`
	Issuer     string `json:"issuer"     yaml:"issuer"`
	Capability string `json:"capability" yaml:"capability"`
	Subject    string `json:"subject"    yaml:"subject"`
	Error      string `json:"error"      yaml:"error"`
}
