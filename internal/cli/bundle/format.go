package bundle

import (
	"io"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/cli/globals"
)

// docFormat reports the structured output format asked for with
// --format (the flag when given, else the global), lower-cased, and
// whether it is one (json or yaml). Every other value keeps the human
// text.
func docFormat(cmd *cobra.Command) (string, bool) {
	f, _ := cmd.Flags().GetString("format")
	if f == "" {
		f = globals.Format()
	}
	f = strings.ToLower(f)
	switch f {
	case output.JSON, output.YAML:
		return f, true
	}
	return f, false
}

// docOut writes the result of a bundle command. Under a structured
// --format it renders doc as the only thing on stdout; otherwise it
// runs human, which prints the unchanged operator text.
func docOut(cmd *cobra.Command, doc func() any, human func(w io.Writer)) error {
	if f, ok := docFormat(cmd); ok {
		return output.Render(cmd.OutOrStdout(), f, doc())
	}
	human(cmd.OutOrStdout())
	return nil
}

// bundleFileDoc is the document of the bundle verbs that act on a user
// bundle file. name and source are the fields `bundle list` rows use;
// the remaining fields describe the action.
type bundleFileDoc struct {
	Name              string `json:"name"                          yaml:"name"`
	Source            string `json:"source,omitempty"              yaml:"source,omitempty"`
	Path              string `json:"path"                          yaml:"path"`
	Created           bool   `json:"created,omitempty"             yaml:"created,omitempty"`
	Edited            bool   `json:"edited,omitempty"              yaml:"edited,omitempty"`
	CopiedFromBuiltin bool   `json:"copied_from_builtin,omitempty" yaml:"copied_from_builtin,omitempty"`
}

// bundleDeleteDoc is the document of `bundle delete`.
type bundleDeleteDoc struct {
	Name    string `json:"name"    yaml:"name"`
	Path    string `json:"path"    yaml:"path"`
	Deleted bool   `json:"deleted" yaml:"deleted"`
}

// bundleValidateDoc is the document of `bundle validate`. A file that
// fails validation is an error, not a document.
type bundleValidateDoc struct {
	File  string `json:"file"  yaml:"file"`
	Valid bool   `json:"valid" yaml:"valid"`
}
