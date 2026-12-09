package policy

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"hop.top/aps/internal/cli/dryrun/dryruntest"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
)

func dryRunEnv(t *testing.T, globalsKV map[string]any) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("APS_DATA_PATH", filepath.Join(dir, "data"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "xdata"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("HOME", filepath.Join(dir, "home"))
	v := viper.New()
	for k, val := range globalsKV {
		v.Set(k, val)
	}
	globals.SetViper(v)
	t.Cleanup(func() { globals.SetViper(nil) })
	return dir
}

func runPolicy(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("format", "", "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.AddCommand(NewPolicyCmd())
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(append([]string{"policy"}, args...))
	err := root.Execute()
	return out.String(), err
}

func planEffects(t *testing.T, out string) []string {
	t.Helper()
	var p struct {
		Effects []struct {
			Kind   string `json:"kind"`
			Target string `json:"target"`
		} `json:"effects"`
	}
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		t.Fatalf("stdout is not one plan document: %v\n%s", err, out)
	}
	got := make([]string, 0, len(p.Effects))
	for _, e := range p.Effects {
		got = append(got, e.Kind+" "+e.Target)
	}
	return got
}

func TestSetDryRunWritesNothing(t *testing.T) {
	dir := dryRunEnv(t, map[string]any{"workspace": "ws-1"})
	before := dryruntest.Snapshot(t, dir)

	out, err := runPolicy(t, "set", "--mode", "allow-list", "--add-allow", "dev-1", "--dry-run", "--format", "json")
	if err != nil {
		t.Fatalf("policy set --dry-run: %v", err)
	}
	if got := planEffects(t, out); len(got) != 1 || got[0] != "update policy:ws-1" {
		t.Errorf("effects = %v", got)
	}
	dryruntest.Equal(t, before, dir)
	if _, err := os.Stat(filepath.Join(dir, "data")); err == nil {
		t.Logf("data dir exists (created by the env, not by the command)")
	}
}

func TestTrustSetDryRunWritesNothing(t *testing.T) {
	dir := dryRunEnv(t, map[string]any{"profile": "worker"})
	if err := core.CreateProfile("worker", core.Profile{ID: "worker", DisplayName: "worker"}); err != nil {
		t.Fatal(err)
	}
	before := dryruntest.Snapshot(t, dir)

	out, err := runPolicy(t, "trust", "set", "--require-identity", "--allowed-issuers", "did:key:z1", "--dry-run", "--format", "json")
	if err != nil {
		t.Fatalf("policy trust set --dry-run: %v", err)
	}
	if got := planEffects(t, out); len(got) != 2 {
		t.Errorf("effects = %v, want the capability and the trust policy", got)
	}
	dryruntest.Equal(t, before, dir)

	p, err := core.LoadProfile("worker")
	if err != nil {
		t.Fatal(err)
	}
	if p.Trust != nil || core.ProfileHasCapability(p, "agntcy-trust") {
		t.Errorf("dry run changed the profile: trust=%v", p.Trust)
	}
}
