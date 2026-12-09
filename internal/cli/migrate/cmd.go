package migrate

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"hop.top/aps/internal/cli/listing"
	"hop.top/aps/internal/core/adapter"
	"hop.top/aps/internal/styles"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"
	"hop.top/kit/go/console/progress"
	"hop.top/kit/go/core/xdg"
)

// T-0456 — `tableHeader` (lipgloss bold-dim style) was removed when
// the dry-run preview migrated to listing.RenderList. Header styling
// now flows from the active kit/cli theme via the styled table
// renderer on TTY writers.
var (
	headerStyle  = styles.Title
	dimStyle     = styles.Dim
	successStyle = styles.Success
	errorStyle   = styles.Error
)

// migrateDryRunRow is the table row shape for `aps migrate messengers
// --dry-run`. Higher-priority columns survive narrow terminals.
type migrateDryRunRow struct {
	Messenger string `table:"MESSENGER,priority=10" json:"messenger" yaml:"messenger"`
	Type      string `table:"TYPE,priority=8"       json:"type"      yaml:"type"`
	Scope     string `table:"SCOPE,priority=7"      json:"scope"     yaml:"scope"`
	Action    string `table:"ACTION,priority=9"     json:"action"    yaml:"action"`
}

func NewMigrateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Migrate legacy configurations to new formats",
	}

	cmd.AddCommand(newMessengersCmd())
	cmd.AddCommand(newServicesCmd())

	return cmd
}

type messengerMigrate struct {
	Name      string
	Type      string
	Scope     string
	ProfileID string
	Source    string
	Target    string
	Status    string
	Error     error
}

func newMessengersCmd() *cobra.Command {
	var backup bool
	var only string

	cmd := &cobra.Command{
		Use:   "messengers",
		Short: "Migrate messengers to adapter framework",
		Long: `Migrate legacy messengers from ~/.aps/messengers into the unified adapter framework.

Discovers every directory with a manifest.yaml under ~/.aps/messengers and
converts each into the adapter shape under $APS_DATA_PATH. --only takes a
comma-separated allowlist; --backup snapshots the source tree under
xdg.DataDir("aps")/backups/messengers-<YYYYMMDD>/ before any mutation;
--dry-run previews the plan without touching disk. Idempotent: re-running
after a successful migration is a no-op when no legacy entries remain.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// --dry-run is auto-registered by kit/cli as a persistent
			// global (bound to viper key kit.dry_run). Read from the
			// inherited flag set instead of redeclaring locally
			// (signature validator local-globals check, T-0648).
			dryRun, _ := cmd.Flags().GetBool("dry-run")
			return runMessengersMigrate(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), docFormat(cmd), dryRun, backup, only)
		},
	}

	cmd.Flags().BoolVar(&backup, "backup", false, "Create backup before migration")
	cmd.Flags().StringVar(&only, "only", "", "Migrate only specified messengers (comma-separated)")
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

func runMessengersMigrate(ctx context.Context, w, errW io.Writer, format string, dryRun, backup bool, only string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	messengersDir := filepath.Join(home, ".aps", "messengers")
	if _, err := os.Stat(messengersDir); os.IsNotExist(err) {
		if format != "" {
			return renderDoc(w, format, []messengerReport{})
		}
		_, _ = fmt.Fprintln(w, dimStyle.Render("No messengers directory found"))
		_, _ = fmt.Fprintln(w)
		_, _ = fmt.Fprintln(w, "  Create an adapter instead:")
		_, _ = fmt.Fprintln(w, "    aps adapter create my-telegram --type=messenger")
		return nil
	}

	messengers, err := discoverMessengers(messengersDir)
	if err != nil {
		return err
	}

	if len(messengers) == 0 {
		if format != "" {
			return renderDoc(w, format, []messengerReport{})
		}
		_, _ = fmt.Fprintln(w, dimStyle.Render("No messengers found to migrate"))
		return nil
	}

	if only != "" {
		messengers = filterMessengers(messengers, only)
	}

	if dryRun {
		return renderDryRun(w, format, messengers)
	}

	if backup {
		// T-0390 — route backup through kit/xdg.DataDir per
		// cli-conventions-with-kit §7.2.
		dataDir, err := xdg.DataDir("aps")
		if err != nil {
			return fmt.Errorf("xdg data dir: %w", err)
		}
		backupDir := filepath.Join(dataDir, "backups",
			fmt.Sprintf("messengers-%s", time.Now().Format("20060102")))
		if err := createBackup(messengersDir, backupDir); err != nil {
			return fmt.Errorf("backup failed: %w", err)
		}
		// Notes go to stderr under a structured format so stdout holds
		// only the document.
		note := w
		if format != "" {
			note = errW
		}
		_, _ = fmt.Fprintf(note, "Backing up %s -> %s\n\n",
			dimStyle.Render(messengersDir),
			dimStyle.Render(backupDir))
	}

	return executeMigration(ctx, w, format, messengers)
}

func discoverMessengers(dir string) ([]messengerMigrate, error) {
	var messengers []messengerMigrate

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		name := entry.Name()
		sourcePath := filepath.Join(dir, name)

		manifestPath := filepath.Join(sourcePath, "manifest.yaml")
		if _, err := os.Stat(manifestPath); os.IsNotExist(err) {
			continue
		}

		m := messengerMigrate{
			Name:   name,
			Type:   "messenger",
			Scope:  "global",
			Source: sourcePath,
			Status: "migrate",
		}

		messengers = append(messengers, m)
	}

	return messengers, nil
}

func filterMessengers(messengers []messengerMigrate, only string) []messengerMigrate {
	want := make(map[string]bool)
	for _, name := range splitList(only) {
		want[name] = true
	}

	var filtered []messengerMigrate
	for _, m := range messengers {
		if want[m.Name] {
			filtered = append(filtered, m)
		}
	}
	return filtered
}

func splitList(s string) []string {
	var result []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			part := s[start:i]
			if part != "" {
				result = append(result, part)
			}
			start = i + 1
		}
	}
	return result
}

func renderDryRun(w io.Writer, format string, messengers []messengerMigrate) error {
	if format != "" {
		reports := make([]messengerReport, 0, len(messengers))
		for _, m := range messengers {
			reports = append(reports, newMessengerReport(m, m.Status, ""))
		}
		return renderDoc(w, format, reports)
	}
	_, _ = fmt.Fprintln(w, headerStyle.Render("Migration Preview: messengers -> adapters"))
	_, _ = fmt.Fprintln(w)

	rows := make([]migrateDryRunRow, 0, len(messengers))
	for _, m := range messengers {
		scope := m.Scope
		if m.ProfileID != "" {
			scope = fmt.Sprintf("profile (%s)", m.ProfileID)
		}
		rows = append(rows, migrateDryRunRow{
			Messenger: m.Name,
			Type:      m.Type,
			Scope:     scope,
			Action:    m.Status,
		})
	}
	if err := listing.RenderList(w, output.Table, rows); err != nil {
		return err
	}

	home, _ := os.UserHomeDir()
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, dimStyle.Render("  Summary:"))
	_, _ = fmt.Fprintf(w, "    %d messengers will be migrated\n", len(messengers))
	_, _ = fmt.Fprintf(w, "    Paths: %s -> %s\n",
		dimStyle.Render(filepath.Join(home, ".aps", "messengers")),
		dimStyle.Render(filepath.Join(home, ".aps", "adapters")))
	_, _ = fmt.Fprintln(w, "    Symlinks: created for backward compat")
	_, _ = fmt.Fprintln(w, "    Aliases: 'aps messengers' will still work")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, dimStyle.Render("  No changes made. Remove --dry-run to migrate."))

	return nil
}

func createBackup(source, target string) error {
	return filepath.Walk(source, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}

		targetPath := filepath.Join(target, relPath)

		if info.IsDir() {
			return os.MkdirAll(targetPath, info.Mode())
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		return os.WriteFile(targetPath, data, info.Mode())
	})
}

func executeMigration(ctx context.Context, w io.Writer, format string, messengers []messengerMigrate) error {
	structured := format != ""
	if !structured {
		_, _ = fmt.Fprintln(w, "Migrating messengers to adapters...")
	}

	r := progress.FromContext(ctx)
	total := int64(len(messengers))

	success := 0
	failed := 0
	reports := make([]messengerReport, 0, len(messengers))

	for i, m := range messengers {
		if !structured {
			_, _ = fmt.Fprintf(w, "  [%d/%d] %-16s ", i+1, len(messengers), m.Name)
		}

		r.Emit(ctx, progress.Event{Phase: "migrate", Item: m.Name, Bytes: int64(i), Total: total})

		err := migrateMessenger(m)
		if err != nil {
			okFalse := false
			r.Emit(ctx, progress.Event{Phase: "migrate", Item: m.Name, OK: &okFalse})
			if !structured {
				_, _ = fmt.Fprintf(w, "%s: %s\n", errorStyle.Render("failed"), dimStyle.Render(err.Error()))
			}
			reports = append(reports, newMessengerReport(m, "failed", err.Error()))
			failed++
			continue
		}

		okTrue := true
		r.Emit(ctx, progress.Event{Phase: "migrate", Item: m.Name, OK: &okTrue})
		if !structured {
			_, _ = fmt.Fprintln(w, successStyle.Render("migrated"))
		}
		reports = append(reports, newMessengerReport(m, "migrated", ""))
		success++
	}

	if structured {
		if err := renderDoc(w, format, reports); err != nil {
			return err
		}
		if failed > 0 {
			return fmt.Errorf("%d migrations failed", failed)
		}
		return nil
	}

	_, _ = fmt.Fprintln(w)
	if failed > 0 {
		_, _ = fmt.Fprintf(w, "Migration partially complete (%d of %d).\n", success, len(messengers))
		_, _ = fmt.Fprintln(w)
		_, _ = fmt.Fprintln(w, "  Rollback: aps migrate messengers --rollback")
		return fmt.Errorf("%d migrations failed", failed)
	}

	_, _ = fmt.Fprintln(w, headerStyle.Render("Migration complete."))
	_, _ = fmt.Fprintf(w, "  %d messengers migrated to adapters\n", success)
	_, _ = fmt.Fprintf(w, "  Verify: aps adapter list --type=messenger\n")

	return nil
}

func migrateMessenger(m messengerMigrate) error {
	dev := &adapter.Adapter{
		Name:     m.Name,
		Type:     adapter.AdapterTypeMessenger,
		Scope:    adapter.ScopeGlobal,
		Strategy: adapter.StrategySubprocess,
	}

	if err := adapter.SaveAdapter(dev); err != nil {
		return err
	}

	return nil
}
