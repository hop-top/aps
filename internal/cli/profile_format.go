package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
)

// profileDocFormat reports the structured output format asked for with
// --format, lower-cased, and whether it is one (json or yaml). Every
// other value, the empty default included, keeps the human text.
func profileDocFormat() (string, bool) {
	f := strings.ToLower(globals.Format())
	switch f {
	case output.JSON, output.YAML:
		return f, true
	}
	return f, false
}

// profileDocOut writes the result of a profile command. Under a
// structured --format it renders the document build returns as the only
// thing on stdout; otherwise it runs human, which prints the unchanged
// operator text. build runs only for structured output, so the human
// path pays no extra reads.
func profileDocOut(cmd *cobra.Command, build func() (any, error), human func(w io.Writer)) error {
	if f, ok := profileDocFormat(); ok {
		doc, err := build()
		if err != nil {
			return err
		}
		return output.Render(cmd.OutOrStdout(), f, doc)
	}
	human(cmd.OutOrStdout())
	return nil
}

// profileRecordDoc is the document of a profile write verb: the profile
// record with the same fields `profile show` prints, plus the action
// fields of the verb.
type profileRecordDoc struct {
	core.Profile `yaml:",inline"`

	UpdatedFields      []string `json:"updated_fields,omitempty"      yaml:"updated_fields,omitempty"`
	Capability         string   `json:"capability,omitempty"          yaml:"capability,omitempty"`
	Added              bool     `json:"added,omitempty"               yaml:"added,omitempty"`
	Removed            bool     `json:"removed,omitempty"             yaml:"removed,omitempty"`
	DryRun             bool     `json:"dry_run,omitempty"             yaml:"dry_run,omitempty"`
	LinkedCapabilities []string `json:"linked_capabilities,omitempty" yaml:"linked_capabilities,omitempty"`
	SkippedCapability  []string `json:"skipped_capabilities,omitempty" yaml:"skipped_capabilities,omitempty"`
}

// profileDeleteDoc is the document of `profile delete`.
type profileDeleteDoc struct {
	ID      string `json:"id"      yaml:"id"`
	Deleted bool   `json:"deleted" yaml:"deleted"`
}

// profilePathDoc is the document of the verbs that write a file for a
// profile (`profile share`, `profile export --out`).
type profilePathDoc struct {
	ID            string `json:"id"                       yaml:"id"`
	Path          string `json:"path"                     yaml:"path"`
	BundleVersion string `json:"bundle_version,omitempty" yaml:"bundle_version,omitempty"`
}

// profileLoadRecord loads the stored profile as the base of a write
// verb's document.
func profileLoadRecord(id string, extra func(*profileRecordDoc)) (any, error) {
	p, err := core.LoadProfile(id)
	if err != nil {
		return nil, fmt.Errorf("load profile %q: %w", id, err)
	}
	doc := profileRecordDoc{Profile: *p}
	if extra != nil {
		extra(&doc)
	}
	return doc, nil
}
