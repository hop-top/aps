package migrate

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/cli/listing"
	"hop.top/aps/internal/core"
	"hop.top/aps/internal/fsperm"
)

// Actions of a service in the report.
const (
	actionMigrate  = "migrate"
	actionMigrated = "migrated"
	actionFailed   = "failed"
)

// serviceRow is the table row of `aps migrate services`.
type serviceRow struct {
	Service string `table:"SERVICE,priority=10" json:"service" yaml:"service"`
	From    string `table:"FROM,priority=8"     json:"from"    yaml:"from"`
	To      string `table:"TO,priority=9"       json:"to"      yaml:"to"`
	Missing string `table:"MISSING,priority=7"  json:"missing" yaml:"missing"`
	Action  string `table:"ACTION,priority=6"   json:"action"  yaml:"action"`
}

// serviceReport is the structured form of a service in the report (--format
// json, yaml). It holds names and file paths, never a value of a secret.
type serviceReport struct {
	Service string        `json:"service"           yaml:"service"`
	From    string        `json:"from"              yaml:"from"`
	To      string        `json:"to"                yaml:"to"`
	File    string        `json:"file,omitempty"    yaml:"file,omitempty"`
	Action  string        `json:"action"            yaml:"action"`
	Missing []missingName `json:"missing"           yaml:"missing"`
	Error   string        `json:"error,omitempty"   yaml:"error,omitempty"`
}

// missingName is an option or env binding the operator still has to supply.
type missingName struct {
	// Name is the option or binding, with its reason in parentheses when the
	// migration gave one.
	Name string `json:"name" yaml:"name"`
	// Kind is "option" or "env".
	Kind string `json:"kind" yaml:"kind"`
	// Set is the `aps service add` flag that sets it.
	Set string `json:"set" yaml:"set"`
}

func newServicesCmd() *cobra.Command {
	var backup bool
	var only string

	cmd := &cobra.Command{
		Use:   "services",
		Short: "Move services of retired adapters to their uma-hosted form",
		Long: `Rewrite every service whose adapter was retired into the uma-hosted adapter that
replaces it.

Finds each service whose type and adapter have a registered migration, maps the
options and env bindings that have a uma equivalent, and saves the result under
the same service id. A service the old configuration cannot fully supply is saved
anyway and reported with the options or bindings still to set: each is named with
the "aps service add" flag that sets it. Nothing is invented and no secret value
is printed.

--only takes a comma-separated list of service ids; --backup copies each
service file under $APS_DATA_PATH/backups/services-<YYYYMMDD>/ before it is
rewritten; --dry-run previews the plan without touching disk. --format json
and --format yaml print the report as data. Idempotent: a migrated service no
longer matches, so a second run finds nothing.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dryRun, _ := cmd.Flags().GetBool("dry-run")
			return runServicesMigrate(cmd, dryRun || globals.DryRun(), backup, only)
		},
	}

	cmd.Flags().BoolVar(&backup, "backup", false, "Copy each service file before it is rewritten")
	cmd.Flags().StringVar(&only, "only", "", "Migrate only these service ids (comma-separated)")
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

func runServicesMigrate(cmd *cobra.Command, dryRun, backup bool, only string) error {
	out := cmd.OutOrStdout()
	services, err := core.ListServices()
	if err != nil {
		// Services that did load are still migrated.
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: some services could not be read: %v\n", err)
	}
	plans := retiredPlans(services, only)
	format := globals.Format()
	structured := format == output.JSON || format == output.YAML

	reports := make([]serviceReport, 0, len(plans))
	for _, plan := range plans {
		reports = append(reports, newServiceReport(plan))
	}

	failed := 0
	if !dryRun && len(plans) > 0 {
		backupDir, n, err := applyPlans(plans, reports, backup)
		if err != nil {
			return err
		}
		failed = n
		if backupDir != "" && !structured {
			_, _ = fmt.Fprintf(out, "Backed up the service files to %s\n\n", dimStyle.Render(backupDir))
		}
	}

	if structured {
		if err := listing.RenderList(out, format, reports); err != nil {
			return err
		}
	} else if err := renderServicesTable(out, reports, dryRun); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d services could not be migrated", failed, len(plans))
	}
	return nil
}

// applyPlans saves each planned service and records the outcome in its report;
// it returns the backup directory, when one was made, and how many failed.
func applyPlans(plans []core.ServiceMigrationPlan, reports []serviceReport, backup bool) (backupDir string, failed int, err error) {
	if backup {
		if backupDir, err = backupServices(plans); err != nil {
			return "", 0, fmt.Errorf("backup failed: %w", err)
		}
	}
	for i, plan := range plans {
		if err := core.SaveService(plan.Service); err != nil {
			reports[i].Action = actionFailed
			reports[i].Error = err.Error()
			failed++
			continue
		}
		reports[i].Action = actionMigrated
	}
	return backupDir, failed, nil
}

// retiredPlans plans the migration of every service of a retired adapter,
// narrowed to the ids of only when it is set, ordered by id.
func retiredPlans(services []*core.ServiceConfig, only string) []core.ServiceMigrationPlan {
	want := map[string]bool{}
	for _, id := range splitList(only) {
		want[strings.TrimSpace(id)] = true
	}
	var plans []core.ServiceMigrationPlan
	for _, svc := range services {
		if len(want) > 0 && !want[svc.ID] {
			continue
		}
		if plan, ok := core.PlanServiceMigration(svc); ok {
			plans = append(plans, plan)
		}
	}
	sort.Slice(plans, func(i, j int) bool { return plans[i].ID < plans[j].ID })
	return plans
}

func newServiceReport(plan core.ServiceMigrationPlan) serviceReport {
	report := serviceReport{
		Service: plan.ID,
		From:    plan.From,
		To:      plan.UmaAdapter,
		Action:  actionMigrate,
		Missing: make([]missingName, 0, len(plan.Missing)),
	}
	if path, err := core.GetServicePath(plan.ID); err == nil {
		report.File = path
	}
	for _, name := range plan.Missing {
		report.Missing = append(report.Missing, describeMissing(name))
	}
	return report
}

// envBindingName is the shape of an env binding name (TELEGRAM_BOT_TOKEN).
var envBindingName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// optionFlags are the options that have a named `aps service add` flag.
var optionFlags = map[string]string{
	"bot_user_id":         "--bot-user-id <id>",
	"require_bot_mention": "--require-bot-mention",
}

// describeMissing says how to set a missing name, given as the migration
// reported it: the option or binding, then an optional reason in parentheses.
func describeMissing(name string) missingName {
	key, _, _ := strings.Cut(name, " ")
	if envBindingName.MatchString(key) {
		return missingName{Name: name, Kind: "env", Set: "--env " + key + "=secret:NAME"}
	}
	set, ok := optionFlags[key]
	if !ok {
		set = "--option " + key + "=<value>"
	}
	return missingName{Name: name, Kind: "option", Set: set}
}

func renderServicesTable(out io.Writer, reports []serviceReport, dryRun bool) error {
	if len(reports) == 0 {
		_, _ = fmt.Fprintln(out, dimStyle.Render("No services use a retired adapter"))
		return nil
	}
	title := "Migrating services to their uma-hosted adapters"
	if dryRun {
		title = "Migration preview: services -> uma-hosted adapters"
	}
	_, _ = fmt.Fprintln(out, headerStyle.Render(title))
	_, _ = fmt.Fprintln(out)

	rows := make([]serviceRow, 0, len(reports))
	for _, r := range reports {
		missing := "-"
		if len(r.Missing) > 0 {
			missing = fmt.Sprintf("%d to set", len(r.Missing))
		}
		rows = append(rows, serviceRow{Service: r.Service, From: r.From, To: r.To, Missing: missing, Action: r.Action})
	}
	if err := listing.RenderList(out, output.Table, rows); err != nil {
		return err
	}

	pending := false
	for _, r := range reports {
		if r.Error != "" {
			_, _ = fmt.Fprintf(out, "\n%s %s: %s\n", errorStyle.Render("failed"), r.Service, r.Error)
		}
		if len(r.Missing) == 0 {
			continue
		}
		if !pending {
			_, _ = fmt.Fprintln(out)
			pending = true
		}
		_, _ = fmt.Fprintf(out, "%s needs, before it serves:\n", r.Service)
		for _, m := range r.Missing {
			_, _ = fmt.Fprintf(out, "  %-52s %s\n", m.Name, dimStyle.Render(m.Set))
		}
		if r.File != "" {
			_, _ = fmt.Fprintf(out, "  set them in %s, or re-add the service: `aps service add %s --type uma --uma-adapter %s ... --force`\n",
				r.File, r.Service, r.To)
		}
	}
	_, _ = fmt.Fprintln(out)
	if dryRun {
		_, _ = fmt.Fprintln(out, dimStyle.Render("  No changes made. Remove --dry-run to migrate."))
	}
	return nil
}

// backupServices copies the file of each service to be rewritten under the
// data dir, owner-only: a service file can hold a literal secret.
func backupServices(plans []core.ServiceMigrationPlan) (string, error) {
	dataDir, err := core.GetDataDir()
	if err != nil {
		return "", fmt.Errorf("data dir: %w", err)
	}
	dir := filepath.Join(dataDir, "backups", "services-"+time.Now().Format("20060102"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create backup dir: %w", err)
	}
	for _, plan := range plans {
		src, err := core.GetServicePath(plan.ID)
		if err != nil {
			return "", fmt.Errorf("service %s: %w", plan.ID, err)
		}
		data, err := os.ReadFile(src) // #nosec G304 -- path from core.GetServicePath
		if err != nil {
			return "", fmt.Errorf("read service %s: %w", plan.ID, err)
		}
		if err := fsperm.WriteSecret(filepath.Join(dir, plan.ID+".yaml"), data, 0o600); err != nil {
			return "", fmt.Errorf("write backup of %s: %w", plan.ID, err)
		}
	}
	return dir, nil
}
