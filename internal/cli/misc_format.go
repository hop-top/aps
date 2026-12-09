package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/cli/globals"
)

// miscDocFormat returns json or yaml when the command asked for a
// structured document (--format flag, else the global), and "" for the
// human view.
func miscDocFormat(cmd *cobra.Command) string {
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

func miscRenderDoc(w io.Writer, format string, v any) error {
	if err := output.Render(w, format, v); err != nil {
		return fmt.Errorf("render: %w", err)
	}
	return nil
}

// actionDoc is the structured form of one action: the id/title/type of
// `action list` plus the fields `action show` adds.
type actionDoc struct {
	ID           string `json:"id"            yaml:"id"`
	Title        string `json:"title"         yaml:"title"`
	Type         string `json:"type"          yaml:"type"`
	Path         string `json:"path"          yaml:"path"`
	AcceptsStdin bool   `json:"accepts_stdin" yaml:"accepts_stdin"`
}

// actionPreviewDoc is the structured outcome of `action run --dry-run`.
type actionPreviewDoc struct {
	Profile string `json:"profile" yaml:"profile"`
	Action  string `json:"action"  yaml:"action"`
	Path    string `json:"path"    yaml:"path"`
	DryRun  bool   `json:"dry_run" yaml:"dry_run"`
}

// docsDoc is the structured outcome of `docs`.
type docsDoc struct {
	Path string `json:"path" yaml:"path"`
}

// voiceServiceDoc is the structured state of the voice backend service.
type voiceServiceDoc struct {
	State   string `json:"state"   yaml:"state"`
	Running bool   `json:"running" yaml:"running"`
}

func writeActionShow(w io.Writer, format string, a *actionDoc) error {
	if format != "" {
		return miscRenderDoc(w, format, a)
	}
	_, _ = fmt.Fprintf(w, "ID: %s\n", a.ID)
	_, _ = fmt.Fprintf(w, "Title: %s\n", a.Title)
	_, _ = fmt.Fprintf(w, "Type: %s\n", a.Type)
	_, _ = fmt.Fprintf(w, "Path: %s\n", a.Path)
	_, _ = fmt.Fprintf(w, "Accepts Stdin: %v\n", a.AcceptsStdin)
	return nil
}

func writeActionPreview(w io.Writer, format, profileID, actionID, path string) error {
	if format != "" {
		return miscRenderDoc(w, format, actionPreviewDoc{Profile: profileID, Action: actionID, Path: path, DryRun: true})
	}
	_, _ = fmt.Fprintf(w, "Would run action '%s' from profile '%s'\n", actionID, profileID)
	_, _ = fmt.Fprintf(w, "Path: %s\n", path)
	return nil
}

func writeDocsResult(w io.Writer, format, dest string) error {
	if format != "" {
		return miscRenderDoc(w, format, docsDoc{Path: dest})
	}
	_, _ = fmt.Fprintf(w, "Documentation generated at: %s\n", dest)
	return nil
}

// writeVoiceService prints the voice backend state; human is the text
// the plain view shows for it.
func writeVoiceService(w io.Writer, format string, running bool, human string) error {
	if format != "" {
		state := "stopped"
		if running {
			state = "running"
		}
		return miscRenderDoc(w, format, voiceServiceDoc{State: state, Running: running})
	}
	_, _ = fmt.Fprintln(w, human)
	return nil
}
