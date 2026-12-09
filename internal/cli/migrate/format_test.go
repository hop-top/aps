package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// legacyMessengers seeds $HOME/.aps/messengers with one manifest-bearing
// directory per name, under a temp HOME and data dir.
func legacyMessengers(t *testing.T, names ...string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APS_DATA_PATH", t.TempDir())
	for _, n := range names {
		dir := filepath.Join(home, ".aps", "messengers", n)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.yaml"), []byte("name: "+n+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func decodeList(t *testing.T, format, out string) []map[string]any {
	t.Helper()
	var v []map[string]any
	var err error
	if format == "json" {
		err = json.Unmarshal([]byte(out), &v)
	} else {
		err = yaml.Unmarshal([]byte(out), &v)
	}
	if err != nil {
		t.Fatalf("stdout is not one %s document: %v\n%q", format, err, out)
	}
	return v
}

func TestMigrateMessengersStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			// No legacy directory at all: an empty list, not prose.
			t.Setenv("HOME", t.TempDir())
			t.Setenv("APS_DATA_PATH", t.TempDir())
			var out, errb bytes.Buffer
			if err := runMessengersMigrate(context.Background(), &out, &errb, format, false, false, ""); err != nil {
				t.Fatal(err)
			}
			if rows := decodeList(t, format, out.String()); len(rows) != 0 {
				t.Errorf("empty = %v, want []", rows)
			}

			legacyMessengers(t, "telegram", "discord")

			out.Reset()
			if err := runMessengersMigrate(context.Background(), &out, &errb, format, true, false, ""); err != nil {
				t.Fatal(err)
			}
			rows := decodeList(t, format, out.String())
			if len(rows) != 2 || rows[0]["action"] != "migrate" || rows[0]["type"] != "messenger" || rows[0]["scope"] != "global" {
				t.Errorf("dry-run rows = %v", rows)
			}

			out.Reset()
			if err := runMessengersMigrate(context.Background(), &out, &errb, format, false, true, ""); err != nil {
				t.Fatal(err)
			}
			rows = decodeList(t, format, out.String())
			if len(rows) != 2 || rows[0]["action"] != "migrated" {
				t.Errorf("run rows = %v", rows)
			}
			if !strings.Contains(errb.String(), "Backing up") {
				t.Errorf("backup note must go to stderr, got %q", errb.String())
			}
		})
	}
}

func TestMigrateMessengersHumanUnchanged(t *testing.T) {
	legacyMessengers(t, "telegram")
	var out, errb bytes.Buffer
	if err := runMessengersMigrate(context.Background(), &out, &errb, "", false, false, ""); err != nil {
		t.Fatal(err)
	}
	want := "Migrating messengers to adapters...\n  [1/1] telegram         migrated\n\nMigration complete.\n  1 messengers migrated to adapters\n  Verify: aps adapter list --type=messenger\n"
	if out.String() != want {
		t.Errorf("human = %q, want %q", out.String(), want)
	}
}
