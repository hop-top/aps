package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"hop.top/aps/internal/cli/globals"
	collab "hop.top/aps/internal/core/collaboration"
	"hop.top/aps/internal/storage"
	"hop.top/aps/internal/styles"
	"hop.top/kit/go/console/output"
)

var (
	// Shared styles used by merged conflict/audit subcommands.
	// T-0456 — collabTableHeader / tableHeader / newTabWriter were
	// removed when the workspace tables migrated to listing.RenderList
	// (kit-themed styled output via output.WithTableStyle on TTY).
	headerStyle  = styles.Title
	dimStyle     = styles.Dim
	boldStyle    = styles.Bold
	successStyle = styles.Success
)

// resolveWorkspace determines the workspace from flag, argument or
// active context and resolves it (ID or exact name) to its canonical ID.
func resolveWorkspace(cmd *cobra.Command, args []string) (string, error) {
	mgr, err := getManager()
	if err != nil {
		return "", err
	}

	ref, _ := cmd.Flags().GetString("workspace")
	if ref == "" && len(args) > 0 {
		ref = args[0]
	}
	if ref == "" {
		active, err := mgr.GetActiveWorkspace(cmd.Context())
		if err != nil || active == "" {
			return "", fmt.Errorf("no workspace specified and no active workspace set\n\n  Set one: aps workspace use <workspace>")
		}
		ref = active
	}
	id, err := mgr.Resolve(cmd.Context(), ref)
	var notFound *collab.WorkspaceNotFoundError
	if errors.As(err, &notFound) {
		// Unknown refs pass through unchanged: some workspace-scoped
		// stores (e.g. the global audit sentinel) have no manifest, and
		// commands that need the workspace report not-found themselves.
		return ref, nil
	}
	if err != nil {
		return "", fmt.Errorf("resolving workspace: %w", err)
	}
	return id, nil
}

// resolveProfile determines the profile ID from flag or environment.
func resolveProfile(cmd *cobra.Command) (string, error) {
	p, _ := cmd.Flags().GetString("profile")
	if p != "" {
		return p, nil
	}
	p = os.Getenv("APS_PROFILE")
	if p != "" {
		return p, nil
	}
	return "", fmt.Errorf("no profile specified\n\n  Use: --profile <name> or set APS_PROFILE")
}

// stdinIsTerminal reports whether stdin is an interactive terminal.
// Variable so tests can force either mode.
var stdinIsTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// getStorage creates a CollaborationStorage with the default root.
func getStorage() (*storage.CollaborationStorage, error) {
	return storage.NewCollaborationStorage("")
}

// getManager creates a Manager with default storage.
func getManager() (*collab.Manager, error) {
	store, err := getStorage()
	if err != nil {
		return nil, err
	}
	return collab.NewManager(store), nil
}

// isJSON returns true if the legacy --json flag is set.
func isJSON(cmd *cobra.Command) bool {
	j, _ := cmd.Flags().GetBool("json")
	return j
}

// formatOf resolves the output format for a command. An explicit
// --format wins; otherwise the legacy --json flag selects json;
// otherwise the global (config/env backed) format applies. Empty means
// the default human rendering.
func formatOf(cmd *cobra.Command) string {
	if f := cmd.Flags().Lookup("format"); f != nil && f.Changed {
		return strings.ToLower(f.Value.String())
	}
	if isJSON(cmd) {
		return output.JSON
	}
	f, _ := cmd.Flags().GetString("format")
	if f == "" {
		f = globals.Format()
	}
	return strings.ToLower(f)
}

// legacyJSON reports whether --json is set and no explicit --format
// overrides it. Commands whose --format already renders rows use it to
// keep the pre-existing --json document.
func legacyJSON(cmd *cobra.Command) bool {
	if f := cmd.Flags().Lookup("format"); f != nil && f.Changed {
		return false
	}
	return isJSON(cmd)
}

// structured reports whether format asks for a machine-readable
// document on stdout. Everything else gets the human text.
func structured(format string) bool {
	switch format {
	case output.JSON, output.YAML:
		return true
	}
	return false
}

// emit writes v as one json/yaml document on stdout when the command
// resolved a structured format, and reports whether it did. Callers
// fall through to their human output when it returns false.
func emit(cmd *cobra.Command, v any) (bool, error) {
	format := formatOf(cmd)
	if !structured(format) {
		return false, nil
	}
	return true, renderDoc(cmd.OutOrStdout(), format, v)
}

// renderDoc is the single structured render path. yaml goes through the
// json field names (many domain types carry json tags only, and
// json.RawMessage would otherwise surface as a binary scalar), so both
// formats expose identical keys.
func renderDoc(w io.Writer, format string, v any) error {
	if format == output.YAML {
		generic, err := toGeneric(v)
		if err != nil {
			return err
		}
		v = generic
	}
	return output.Render(w, format, v)
}

// toGeneric round-trips v through its json encoding into plain maps,
// slices and scalars. Integral numbers stay integers.
func toGeneric(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode document: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("decode document: %w", err)
	}
	return normalizeNumbers(out), nil
}

func normalizeNumbers(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			t[k] = normalizeNumbers(e)
		}
		return t
	case []any:
		for i, e := range t {
			t[i] = normalizeNumbers(e)
		}
		return t
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		if f, err := t.Float64(); err == nil {
			return f
		}
		return t.String()
	}
	return v
}

// orEmpty returns s, or an empty non-nil slice so an empty collection
// renders as [] rather than null.
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// addWorkspaceFlag is a no-op. --workspace is a persistent global flag
// declared in cli.Config.Globals (T-0376). Subcommands read it via
// cmd.Flags().GetString("workspace") which falls through to the
// persistent flag set.
func addWorkspaceFlag(cmd *cobra.Command) {}

// addProfileFlag is a no-op. --profile is a persistent global flag
// declared in cli.Config.Globals (T-0376). Subcommands read it via
// cmd.Flags().GetString("profile") which falls through to the
// persistent flag set.
func addProfileFlag(cmd *cobra.Command) {}

// jsonFlagUsage is the help text of the legacy --json flag.
const jsonFlagUsage = "Output as JSON (same as --format json; --format wins when both are given)"

// addJSONFlag adds the --json flag to a command.
func addJSONFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("json", false, jsonFlagUsage)
}

// addForceFlag adds the --force flag to a command.
func addForceFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("force", false, "Skip confirmation")
}

// addLimitFlag adds the --limit flag.
func addLimitFlag(cmd *cobra.Command) {
	cmd.Flags().Int("limit", 25, "Maximum results")
}

// cancelled reports a declined confirmation: human text on stdout, or on
// stderr when stdout is reserved for a structured document.
func cancelled(cmd *cobra.Command, msg string) {
	if structured(formatOf(cmd)) {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), msg)
		return
	}
	fmt.Println(msg)
}

// Field names shared by the structured result documents.
const (
	keyDeviceID    = "device_id"
	keyProfile     = "profile"
	keyStatus      = "status"
	keyWorkspace   = "workspace"
	keyWorkspaceID = "workspace_id"
)
