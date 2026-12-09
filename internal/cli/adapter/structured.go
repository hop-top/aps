package adapter

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/cli/globals"
)

// structuredFormat resolves the structured output format for a command.
// It returns "" when the command should render its human view.
//
// The global --format wins: json and yaml select the matching document.
// Any other value (table, human, unset) keeps the human view unless the
// command's legacy local --json flag is set, which stands for
// --format json. When both are given and conflict, --format wins.
func structuredFormat(legacyJSON bool) string {
	switch f := strings.ToLower(globals.Format()); f {
	case output.JSON, output.YAML:
		return f
	}
	if legacyJSON {
		return output.JSON
	}
	return ""
}

// wantStructured reports whether the command renders a document.
func wantStructured(legacyJSON bool) bool {
	return structuredFormat(legacyJSON) != ""
}

// emitDoc writes v to stdout as one json/yaml document in the format
// resolved by structuredFormat. Callers reach it only on the structured
// path, so the legacy flag is treated as set.
func emitDoc(v any) error {
	return renderDoc(os.Stdout, structuredFormat(true), v)
}

func renderDoc(w io.Writer, format string, v any) error {
	if format == output.YAML {
		// Round-trip through JSON so yaml keys follow the json field
		// names and time values render as RFC 3339 strings (yaml.v3
		// cannot encode a *time.Time held in a map).
		var generic any
		raw, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("render adapter: %w", err)
		}
		if err := json.Unmarshal(raw, &generic); err != nil {
			return fmt.Errorf("render adapter: %w", err)
		}
		v = generic
	}
	if err := output.Render(w, format, v); err != nil {
		return fmt.Errorf("render adapter: %w", err)
	}
	return nil
}

// emitRows writes a row collection as one document; a nil slice renders
// as an empty list.
func emitRows[T any](rows []T) error {
	if rows == nil {
		rows = []T{}
	}
	return emitDoc(rows)
}

// noteWriter is where progress prose goes: stdout for the human view,
// stderr when stdout carries a structured document.
func noteWriter(structured bool) io.Writer {
	if structured {
		return os.Stderr
	}
	return os.Stdout
}

// Field names shared by the structured result documents.
const (
	keyDevice      = "device"
	keyDeviceID    = "device_id"
	keyDryRun      = "dry_run"
	keyLinked      = "linked"
	keyName        = "name"
	keyProfile     = "profile"
	keyRevoked     = "revoked"
	keyState       = "state"
	keyStatus      = "status"
	keyWorkspaceID = "workspace_id"
)
