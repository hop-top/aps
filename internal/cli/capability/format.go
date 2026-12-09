package capability

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
	"hop.top/aps/internal/core/capability"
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

// docOut writes the result of a capability command. Under a structured
// --format it renders the document build returns as the only thing on
// stdout; otherwise it runs human, which prints the unchanged operator
// text. build runs only for structured output.
func docOut(cmd *cobra.Command, build func() (any, error), human func(w io.Writer)) error {
	if f, ok := docFormat(cmd); ok {
		doc, err := build()
		if err != nil {
			return err
		}
		return output.Render(cmd.OutOrStdout(), f, doc)
	}
	human(cmd.OutOrStdout())
	return nil
}

// noteOut prints a side note: on stdout for the human view, on stderr
// under a structured format so stdout stays one document.
func noteOut(cmd *cobra.Command, text string) {
	if _, ok := docFormat(cmd); ok {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), text)
		return
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), text)
}

// capabilityDoc is the document of `capability show` and of the write
// verbs that act on one capability. It carries the fields of a
// `capability list` row (name, source, type, path, tags, description,
// profiles) plus the record details show prints and, for write verbs,
// the action fields. origin is the install source (a URL or path); it
// is not the list row's source (builtin or external).
type capabilityDoc struct {
	Name        string            `json:"name"                    yaml:"name"`
	Source      string            `json:"source"                  yaml:"source"`
	Type        string            `json:"type,omitempty"          yaml:"type,omitempty"`
	Path        string            `json:"path,omitempty"          yaml:"path,omitempty"`
	Tags        []string          `json:"tags,omitempty"          yaml:"tags,omitempty"`
	Description string            `json:"description,omitempty"   yaml:"description,omitempty"`
	Origin      string            `json:"origin,omitempty"        yaml:"origin,omitempty"`
	InstalledAt string            `json:"installed_at,omitempty"  yaml:"installed_at,omitempty"`
	Links       map[string]string `json:"links,omitempty"         yaml:"links,omitempty"`
	Profiles    []string          `json:"profiles,omitempty"      yaml:"profiles,omitempty"`

	Installed bool   `json:"installed,omitempty" yaml:"installed,omitempty"`
	Adopted   bool   `json:"adopted,omitempty"   yaml:"adopted,omitempty"`
	Linked    bool   `json:"linked,omitempty"    yaml:"linked,omitempty"`
	Target    string `json:"target,omitempty"    yaml:"target,omitempty"`
}

// loadCapabilityDoc builds the document of a capability, builtin first
// as `capability show` resolves it, then external.
func loadCapabilityDoc(name string) (capabilityDoc, error) {
	profs, _ := core.ProfilesUsingCapability(name)
	if b, err := capability.GetBuiltin(name); err == nil {
		return capabilityDoc{
			Name:        b.Name,
			Source:      "builtin",
			Description: b.Description,
			Tags:        b.Tags,
			Profiles:    profs,
		}, nil
	}
	c, err := capability.LoadCapability(name)
	if err != nil {
		return capabilityDoc{}, fmt.Errorf("capability '%s' not found", name)
	}
	doc := capabilityDoc{
		Name:        c.Name,
		Source:      "external",
		Type:        string(c.Type),
		Path:        c.Path,
		Tags:        c.Tags,
		Description: c.Description,
		Origin:      c.Source,
		Links:       c.Links,
		Profiles:    profs,
	}
	if !c.InstalledAt.IsZero() {
		doc.InstalledAt = c.InstalledAt.Format("2006-01-02T15:04:05Z07:00")
	}
	return doc, nil
}

// pairDoc is the document of `capability enable|disable`: the
// profile/capability pairing and whether the command changed it.
type pairDoc struct {
	Profile    string `json:"profile"    yaml:"profile"`
	Capability string `json:"capability" yaml:"capability"`
	Enabled    bool   `json:"enabled"    yaml:"enabled"`
	Changed    bool   `json:"changed"    yaml:"changed"`
}

// deleteDoc is the document of `capability delete`. Deleted is false
// when active links held the delete back (no --force); Links is then
// the count that would break.
type deleteDoc struct {
	Name    string `json:"name"            yaml:"name"`
	Deleted bool   `json:"deleted"         yaml:"deleted"`
	Links   int    `json:"links,omitempty" yaml:"links,omitempty"`
}
