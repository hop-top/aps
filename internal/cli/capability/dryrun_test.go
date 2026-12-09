package capability

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"hop.top/aps/internal/cli/dryrun/dryruntest"
	"hop.top/aps/internal/core"
)

type planDoc struct {
	Command string         `json:"command"`
	Args    map[string]any `json:"args"`
	Effects []struct {
		Kind   string `json:"kind"`
		Target string `json:"target"`
	} `json:"effects"`
	Warnings []string `json:"warnings"`
}

func decodePlan(t *testing.T, out string) planDoc {
	t.Helper()
	var p planDoc
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("stdout is not one plan document: %v\n%s", err, out)
	}
	return p
}

// Every capability write verb honours --dry-run: it renders kit's plan
// document and leaves the store, the profile and the filesystem exactly
// as they were.
func TestWriteVerbsHonourDryRun(t *testing.T) {
	isolateStore(t)
	scratch := t.TempDir()
	if err := core.CreateProfile("alpha", core.Profile{ID: "alpha", DisplayName: "alpha"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCap(t, "", "install", "src", "--name", "mytool"); err != nil {
		t.Fatalf("seed install: %v", err)
	}
	adoptSrc := filepath.Join(scratch, "dotfile")
	if err := os.WriteFile(adoptSrc, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkTarget := filepath.Join(scratch, "linked")
	if _, _, err := runCap(t, "", "adopt", filepath.Join(scratch, "dotfile"), "--name", "adopted"); err != nil {
		t.Fatalf("seed adopt: %v", err)
	}
	// adopt moved the file; recreate a fresh source for the dry-run adopt.
	_ = os.Remove(adoptSrc)
	if err := os.WriteFile(adoptSrc, []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCap(t, "", "enable", "alpha", "mytool"); err != nil {
		t.Fatalf("seed enable: %v", err)
	}
	if _, _, err := runCap(t, "", "install", "src", "--name", "spare"); err != nil {
		t.Fatalf("seed install: %v", err)
	}

	cases := []struct {
		name     string
		args     []string
		command  string
		wantKind string
	}{
		{"install", []string{"install", "src2", "--name", "fresh"}, "aps capability install", "create"},
		{"enable", []string{"enable", "alpha", "spare"}, "aps capability enable", "update"},
		{"disable", []string{"disable", "alpha", "mytool"}, "aps capability disable", "update"},
		{"link", []string{"link", "spare", "--target", linkTarget}, "aps capability link", "create"},
		{"adopt", []string{"adopt", adoptSrc, "--name", "adopted2"}, "aps capability adopt", "move"},
		{"delete", []string{"delete", "spare"}, "aps capability delete", "delete"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Dir(os.Getenv("APS_DATA_PATH"))
			before := dryruntest.Snapshot(t, root, scratch)

			out, _, err := runCap(t, "json", append(tc.args, "--dry-run")...)
			if err != nil {
				t.Fatalf("%v --dry-run: %v", tc.args, err)
			}
			plan := decodePlan(t, out)
			if plan.Command == "" || len(plan.Effects) == 0 {
				t.Fatalf("plan has no command or effects: %s", out)
			}
			if plan.Effects[0].Kind != tc.wantKind {
				t.Errorf("first effect kind = %q, want %q", plan.Effects[0].Kind, tc.wantKind)
			}
			dryruntest.Equal(t, before, root, scratch)
		})
	}

	t.Run("table format prints the plan table", func(t *testing.T) {
		out, _, err := runCap(t, "", "enable", "alpha", "spare", "--dry-run")
		if err != nil {
			t.Fatal(err)
		}
		if out == "" {
			t.Error("no plan printed")
		}
	})
}
