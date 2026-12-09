package directory

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/agntcy/discovery"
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
		return fmt.Errorf("render directory: %w", err)
	}
	return nil
}

type deleteDoc struct {
	Profile string `json:"profile" yaml:"profile"`
	Deleted bool   `json:"deleted" yaml:"deleted"`
}

type registerDoc struct {
	Profile    string         `json:"profile"    yaml:"profile"`
	Registered bool           `json:"registered" yaml:"registered"`
	Record     map[string]any `json:"record"     yaml:"record"`
}

type agentDoc struct {
	Name         string   `json:"name"         yaml:"name"`
	DID          string   `json:"did"          yaml:"did"`
	Endpoint     string   `json:"endpoint"     yaml:"endpoint"`
	Capabilities []string `json:"capabilities" yaml:"capabilities"`
}

// writeDeleteResult reports a completed deregistration.
func writeDeleteResult(w io.Writer, format, profileID string) error {
	if format != "" {
		return renderDoc(w, format, deleteDoc{Profile: profileID, Deleted: true})
	}
	_, _ = fmt.Fprintf(w, "Deleted profile %s from AGNTCY Directory\n", profileID)
	return nil
}

// writeRegisterResult reports a completed registration with its record.
func writeRegisterResult(w io.Writer, format, profileID string, record map[string]any) error {
	if format != "" {
		return renderDoc(w, format, registerDoc{Profile: profileID, Registered: true, Record: record})
	}
	formatted, err := discovery.FormatRecord(record)
	if err != nil {
		return fmt.Errorf("failed to format record: %w", err)
	}
	_, _ = fmt.Fprintf(w, "Registered profile %s with AGNTCY Directory\n", profileID)
	_, _ = fmt.Fprintf(w, "OASF Record:\n%s\n", formatted)
	return nil
}

// writeShowRecord prints a fetched OASF record.
func writeShowRecord(w io.Writer, format string, record map[string]any) error {
	if format != "" {
		return renderDoc(w, format, record)
	}
	formatted, err := discovery.FormatRecord(record)
	if err != nil {
		return fmt.Errorf("failed to format record: %w", err)
	}
	_, _ = fmt.Fprintln(w, formatted)
	return nil
}

// writeDiscoverResults prints discovered agents; no match is [] in a
// structured format.
func writeDiscoverResults(w io.Writer, format string, results []discovery.DiscoveryResult) error {
	if format != "" {
		docs := make([]agentDoc, 0, len(results))
		for _, r := range results {
			caps := r.Capabilities
			if caps == nil {
				caps = []string{}
			}
			docs = append(docs, agentDoc{Name: r.Name, DID: r.DID, Endpoint: r.Endpoint, Capabilities: caps})
		}
		return renderDoc(w, format, docs)
	}
	if len(results) == 0 {
		_, _ = fmt.Fprintln(w, "No agents found matching the query.")
		return nil
	}

	_, _ = fmt.Fprintf(w, "Found %d agent(s):\n\n", len(results))
	for _, r := range results {
		_, _ = fmt.Fprintf(w, "  Name: %s\n", r.Name)
		if r.DID != "" {
			_, _ = fmt.Fprintf(w, "  DID:  %s\n", r.DID)
		}
		_, _ = fmt.Fprintf(w, "  URL:  %s\n", r.Endpoint)
		if len(r.Capabilities) > 0 {
			_, _ = fmt.Fprintf(w, "  Caps: %v\n", r.Capabilities)
		}
		_, _ = fmt.Fprintln(w)
	}
	return nil
}
