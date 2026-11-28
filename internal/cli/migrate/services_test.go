package migrate

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
)

const fakeSecret = "literal-secret-value-do-not-print" // #nosec G101 -- fixture value

func init() {
	// A retired pair of the tests' own: the command is generic over the
	// registry, so it needs no real provider.
	core.RegisterServiceMigration("message", "fakeretired", func(svc *core.ServiceConfig) (*core.ServiceConfig, []string) {
		svc.Adapter = core.AdapterUma
		svc.Options[core.OptionUmaAdapter] = core.UmaAdapterTelegram
		return svc, []string{"bot_username", "bot_user_id", "TELEGRAM_WEBHOOK_SECRET_TOKEN (at least 16 bytes)"}
	})
}

func fakeService(id string) *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: id, Type: "message", Adapter: "fakeretired", Profile: "p",
		Env:     map[string]string{"TELEGRAM_BOT_TOKEN": fakeSecret},
		Options: map[string]string{"default_action": "p=a"},
	}
}

// runServices runs `migrate services <args>` on a root carrying the kit
// globals --dry-run and --format, returning what it printed.
func runServices(t *testing.T, format string, args ...string) (stdout string, err error) {
	t.Helper()
	v := viper.New()
	v.Set("format", format)
	globals.SetViper(v)
	t.Cleanup(func() { globals.SetViper(nil) })

	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().Bool("dry-run", false, "preview side effects")
	root.AddCommand(NewMigrateCmd())
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{"migrate", "services"}, args...))
	err = root.Execute()
	return out.String(), err
}

func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("APS_DATA_PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
}

func save(t *testing.T, svc *core.ServiceConfig) {
	t.Helper()
	if err := core.SaveService(svc); err != nil {
		t.Fatalf("SaveService: %v", err)
	}
}

func fileBytes(t *testing.T, id string) []byte {
	t.Helper()
	path, err := core.GetServicePath(id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestMigrateServices_DryRunChangesNothing(t *testing.T) {
	isolate(t)
	save(t, fakeService("a"))
	before := fileBytes(t, "a")

	out, err := runServices(t, "", "--dry-run")
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !bytes.Equal(before, fileBytes(t, "a")) {
		t.Fatal("dry run rewrote the service file")
	}
	for _, want := range []string{"a", "message/fakeretired", "telegram.messages", "migrate", "No changes made"} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run output lacks %q:\n%s", want, out)
		}
	}
	if _, statErr := os.Stat(filepath.Join(os.Getenv("APS_DATA_PATH"), "backups")); statErr == nil {
		t.Error("dry run made a backup")
	}
}

func TestMigrateServices_ApplyWritesAndIsIdempotent(t *testing.T) {
	isolate(t)
	save(t, fakeService("a"))
	save(t, &core.ServiceConfig{
		ID: "native-uma", Type: "message", Adapter: "uma", Profile: "p",
		Options: map[string]string{core.OptionUmaAdapter: "relay.messages"},
	})
	untouched := fileBytes(t, "native-uma")

	out, err := runServices(t, "")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	got, err := core.LoadService("a")
	if err != nil {
		t.Fatal(err)
	}
	if got.Adapter != core.AdapterUma || got.Options[core.OptionUmaAdapter] != core.UmaAdapterTelegram {
		t.Errorf("service not rewritten: %+v", got)
	}
	if got.Env["TELEGRAM_BOT_TOKEN"] != fakeSecret {
		t.Errorf("binding lost: %v", got.Env)
	}
	if !strings.Contains(out, "migrated") {
		t.Errorf("output does not say migrated:\n%s", out)
	}
	if !bytes.Equal(untouched, fileBytes(t, "native-uma")) {
		t.Error("a service of a live adapter was rewritten")
	}

	// A second run finds nothing and rewrites nothing.
	after := fileBytes(t, "a")
	out, err = runServices(t, "")
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if !strings.Contains(out, "No services use a retired adapter") {
		t.Errorf("second run output:\n%s", out)
	}
	if !bytes.Equal(after, fileBytes(t, "a")) {
		t.Error("second run rewrote the service")
	}
}

func TestMigrateServices_ShowsMissingWithFlags(t *testing.T) {
	isolate(t)
	save(t, fakeService("a"))
	out, err := runServices(t, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"bot_username", "--option bot_username=<value>",
		"bot_user_id", "--bot-user-id <id>",
		"TELEGRAM_WEBHOOK_SECRET_TOKEN (at least 16 bytes)", "--env TELEGRAM_WEBHOOK_SECRET_TOKEN=secret:NAME",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, fakeSecret) {
		t.Error("output prints a secret value")
	}
}

func TestMigrateServices_Only(t *testing.T) {
	isolate(t)
	save(t, fakeService("a"))
	save(t, fakeService("b"))
	if _, err := runServices(t, "", "--only", "b"); err != nil {
		t.Fatal(err)
	}
	a, _ := core.LoadService("a")
	b, _ := core.LoadService("b")
	if a.Adapter != "fakeretired" {
		t.Errorf("a was migrated though --only named b: %q", a.Adapter)
	}
	if b.Adapter != core.AdapterUma {
		t.Errorf("b was not migrated: %q", b.Adapter)
	}
}

func TestMigrateServices_Backup(t *testing.T) {
	isolate(t)
	save(t, fakeService("a"))
	before := fileBytes(t, "a")
	if _, err := runServices(t, "", "--backup"); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(os.Getenv("APS_DATA_PATH"), "backups", "services-*", "a.yaml"))
	if len(matches) != 1 {
		t.Fatalf("backup files = %v", matches)
	}
	saved, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, before) {
		t.Error("backup is not the service as it was")
	}
	if info, _ := os.Stat(matches[0]); info.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
		t.Errorf("backup mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestMigrateServices_JSON(t *testing.T) {
	isolate(t)
	save(t, fakeService("a"))
	out, err := runServices(t, "json")
	if err != nil {
		t.Fatal(err)
	}
	var reports []serviceReport
	if err := json.Unmarshal([]byte(out), &reports); err != nil {
		t.Fatalf("output is not a JSON report: %v\n%s", err, out)
	}
	if len(reports) != 1 {
		t.Fatalf("reports = %+v", reports)
	}
	r := reports[0]
	if r.Service != "a" || r.From != "message/fakeretired" || r.To != "telegram.messages" || r.Action != actionMigrated {
		t.Errorf("report = %+v", r)
	}
	if len(r.Missing) != 3 || r.Missing[0].Kind != "option" || r.Missing[2].Kind != "env" ||
		r.Missing[2].Set != "--env TELEGRAM_WEBHOOK_SECRET_TOKEN=secret:NAME" {
		t.Errorf("missing = %+v", r.Missing)
	}
	if strings.Contains(out, fakeSecret) {
		t.Error("JSON report prints a secret value")
	}

	// Dry run, JSON: the same shape, action migrate, nothing written.
	isolate(t)
	save(t, fakeService("a"))
	out, err = runServices(t, "json", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &reports); err != nil || reports[0].Action != actionMigrate {
		t.Fatalf("dry-run report = %v, %v", reports, err)
	}
	if got, _ := core.LoadService("a"); got.Adapter != "fakeretired" {
		t.Error("JSON dry run rewrote the service")
	}
}

func TestMigrateServices_JSONWithNothingToMigrateIsAnEmptyList(t *testing.T) {
	isolate(t)
	out, err := runServices(t, "json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "[]" {
		t.Errorf("output = %q, want []", out)
	}
}
