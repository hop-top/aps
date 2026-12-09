package skill

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"
)

// docFormat returns json or yaml when the command asked for a structured
// document, and "" for the human view.
func docFormat(cmd *cobra.Command) string {
	f := formatOf(cmd)
	if f == output.JSON || f == output.YAML {
		return f
	}
	return ""
}

func renderDoc(w io.Writer, format string, v any) error {
	if err := output.Render(w, strings.ToLower(format), v); err != nil {
		return fmt.Errorf("render skill: %w", err)
	}
	return nil
}

type skillRefDoc struct {
	Name  string `json:"name"  yaml:"name"`
	Bytes int64  `json:"bytes" yaml:"bytes"`
}

type skillShowDoc struct {
	Name          string            `json:"name"           yaml:"name"`
	Description   string            `json:"description"    yaml:"description"`
	License       string            `json:"license"        yaml:"license"`
	Compatibility string            `json:"compatibility"  yaml:"compatibility"`
	Metadata      map[string]string `json:"metadata"       yaml:"metadata"`
	Location      string            `json:"location"       yaml:"location"`
	Source        string            `json:"source"         yaml:"source"`
	Scripts       []string          `json:"scripts"        yaml:"scripts"`
	References    []skillRefDoc     `json:"references"     yaml:"references"`
	Instructions  string            `json:"instructions"   yaml:"instructions"`
}

type skillInstallDoc struct {
	Name      string `json:"name"      yaml:"name"`
	Path      string `json:"path"      yaml:"path"`
	Installed bool   `json:"installed" yaml:"installed"`
	Scope     string `json:"scope"     yaml:"scope"`
}

type skillValidateDoc struct {
	Path        string `json:"path"        yaml:"path"`
	Valid       bool   `json:"valid"       yaml:"valid"`
	Name        string `json:"name"        yaml:"name"`
	Description string `json:"description" yaml:"description"`
	Error       string `json:"error"       yaml:"error"`
}

type skillSuggestDoc struct {
	Suggestions []string `json:"suggestions" yaml:"suggestions"`
}
