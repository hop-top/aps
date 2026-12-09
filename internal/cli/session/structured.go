package session

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/cli/globals"
)

// structuredFormat returns the structured format selected by the global
// --format flag ("json" or "yaml"), or "" for the human view. The legacy
// --json flag of `session inspect` is handled by that command.
func structuredFormat() string {
	f := strings.ToLower(strings.TrimSpace(globals.Format()))
	if f == output.JSON || f == output.YAML {
		return f
	}
	return ""
}

// emitDoc writes v to stdout as one document in the given format.
func emitDoc(format string, v any) error {
	return renderDoc(os.Stdout, format, v)
}

func renderDoc(w io.Writer, format string, v any) error {
	if format == output.YAML {
		// Round-trip through JSON so yaml keys follow the json field
		// names and times render as RFC 3339 strings.
		var generic any
		raw, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("render session: %w", err)
		}
		if err := json.Unmarshal(raw, &generic); err != nil {
			return fmt.Errorf("render session: %w", err)
		}
		v = generic
	}
	if err := output.Render(w, format, v); err != nil {
		return fmt.Errorf("render session: %w", err)
	}
	return nil
}

// noteWriter is where progress prose goes: stdout for the human view,
// stderr when stdout carries a structured document.
func noteWriter(format string) io.Writer {
	if format != "" {
		return os.Stderr
	}
	return os.Stdout
}

type deleteDoc struct {
	ID      string `json:"id"`
	Deleted bool   `json:"deleted"`
	Status  string `json:"status,omitempty"`
}

type terminateDoc struct {
	ID         string   `json:"id"`
	Terminated bool     `json:"terminated"`
	Status     string   `json:"status"`
	Warnings   []string `json:"warnings"`
}

type detachDoc struct {
	ID       string   `json:"id,omitempty"`
	Detached bool     `json:"detached"`
	Count    int      `json:"count"`
	Sessions []string `json:"sessions"`
}

func newDetachDoc(ids []string) detachDoc {
	if ids == nil {
		ids = []string{}
	}
	d := detachDoc{Detached: len(ids) > 0, Count: len(ids), Sessions: ids}
	if len(ids) == 1 {
		d.ID = ids[0]
	}
	return d
}
