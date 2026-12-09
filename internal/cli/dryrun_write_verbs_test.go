package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	kitcli "hop.top/kit/go/console/cli"

	"hop.top/aps/internal/cli/dryrun/dryruntest"
	"hop.top/aps/internal/core"
)

// dryRunVerbs are the write verbs that honour --dry-run through kit's
// plan document. Each must be accepted by kit's dry-run policy on the
// real command tree: an OptOutDryRun annotation makes the real binary
// reject the flag with a USAGE error whatever the unit tests do.
var dryRunVerbs = []string{
	"profile create",
	"profile edit",
	"profile capability add",
	"profile capability remove",
	"capability install",
	"capability enable",
	"capability disable",
	"capability link",
	"capability adopt",
	"capability delete",
	"workspace create",
	"policy set",
	"policy trust set",
	"service add",
	"bundle create",
	"bundle delete",
}

func TestWriteVerbsAcceptDryRunUnderKitPolicy(t *testing.T) {
	for _, path := range dryRunVerbs {
		t.Run(path, func(t *testing.T) {
			c := findCmd(t, strings.Fields(path)...)
			if !kitcli.IsDryRunSupported(c) {
				t.Errorf("%q does not honour --dry-run: kit's policy rejects the flag on it", path)
			}
		})
	}
}

// resetFlags returns every flag in the tree to its default, so one run's
// arguments do not leak into the next.
func resetFlags() {
	var walk func(c *cobra.Command)
	reset := func(f *pflag.Flag) {
		if f.Changed {
			_ = f.Value.Set(f.DefValue)
			f.Changed = false
		}
	}
	walk = func(c *cobra.Command) {
		c.Flags().VisitAll(reset)
		c.PersistentFlags().VisitAll(reset)
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(rootCmd)
}

type planOut struct {
	Command string `json:"command"`
	Effects []struct {
		Kind   string `json:"kind"`
		Target string `json:"target"`
	} `json:"effects"`
}

// runRootJSON runs the real command tree in-process with --dry-run and
// --format json under an isolated store.
func runRootJSON(t *testing.T, args ...string) (planOut, error) {
	t.Helper()
	// Executing the root makes cobra add its default help and completion
	// commands; drop what this run added so the shared tree keeps its
	// registered shape for the tests that walk it.
	known := map[*cobra.Command]bool{}
	for _, c := range rootCmd.Commands() {
		known[c] = true
	}
	t.Cleanup(func() {
		resetFlags()
		for _, c := range rootCmd.Commands() {
			if !known[c] {
				rootCmd.RemoveCommand(c)
			}
		}
	})
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&bytes.Buffer{})
	rootCmd.SetArgs(append(args, "--dry-run", "--format", "json"))
	err := rootCmd.ExecuteContext(context.Background())
	var p planOut
	if err == nil {
		if jerr := json.Unmarshal(out.Bytes(), &p); jerr != nil {
			t.Fatalf("stdout is not one plan document: %v\n%s", jerr, out.String())
		}
	}
	return p, err
}

func isolatedStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("APS_DATA_PATH", filepath.Join(dir, "data"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "xdata"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("APS_PROFILE", "")
	return dir
}

// The profile verbs render kit's plan and write nothing: the store is
// byte-identical before and after.
func TestProfileVerbsHonourDryRun(t *testing.T) {
	dir := isolatedStore(t)
	if err := core.CreateProfile("alpha", core.Profile{ID: "alpha", DisplayName: "Alpha"}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		args     []string
		wantKind string
	}{
		{"create", []string{"profile", "create", "beta", "--display-name", "Beta"}, "create"},
		{"create force over existing", []string{"profile", "create", "alpha", "--force"}, "delete"},
		{"edit", []string{"profile", "edit", "alpha", "--display-name", "Renamed"}, "update"},
		{"add", []string{"profile", "capability", "add", "alpha", "a2a"}, "update"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := dryruntest.Snapshot(t, dir)
			plan, err := runRootJSON(t, tc.args...)
			if err != nil {
				t.Fatalf("%v --dry-run: %v", tc.args, err)
			}
			if plan.Command == "" || len(plan.Effects) == 0 || plan.Effects[0].Kind != tc.wantKind {
				t.Errorf("plan = %+v, want first effect %q", plan, tc.wantKind)
			}
			dryruntest.Equal(t, before, dir)
		})
	}

	t.Run("create of an existing profile still conflicts", func(t *testing.T) {
		before := dryruntest.Snapshot(t, dir)
		_, err := runRootJSON(t, "profile", "create", "alpha")
		if err == nil {
			t.Fatal("dry-run create of an existing profile must fail like a real run")
		}
		dryruntest.Equal(t, before, dir)
	})

	t.Run("remove", func(t *testing.T) {
		if err := core.AddCapabilityToProfile("alpha", "a2a"); err != nil {
			t.Fatal(err)
		}
		before := dryruntest.Snapshot(t, dir)
		plan, err := runRootJSON(t, "profile", "capability", "remove", "alpha", "a2a")
		if err != nil || len(plan.Effects) == 0 {
			t.Fatalf("remove --dry-run: plan=%+v err=%v", plan, err)
		}
		dryruntest.Equal(t, before, dir)
	})
}
