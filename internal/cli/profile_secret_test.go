package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/core"
)

const secretSentinel = "SENTINEL-s3cr3t-value"

func secretFixture(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("APS_DATA_PATH", filepath.Join(home, "data"))
	if err := core.CreateProfile("p1", core.Profile{ID: "p1", DisplayName: "p1"}); err != nil {
		t.Fatal(err)
	}
}

func runSecretCmd(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	profileSecretCmd.SetIn(strings.NewReader(stdin))
	profileSecretCmd.SetOut(&out)
	profileSecretCmd.SetErr(&out)
	profileSecretCmd.SetArgs(args)
	t.Cleanup(func() {
		profileSecretCmd.SetIn(nil)
		profileSecretCmd.SetOut(nil)
		profileSecretCmd.SetErr(nil)
		profileSecretCmd.SetArgs(nil)
	})
	// The group is detached from root here; run the leaf directly.
	leaf, rest, err := profileSecretCmd.Find(args)
	if err != nil {
		t.Fatal(err)
	}
	leaf.SetIn(strings.NewReader(stdin))
	leaf.SetOut(&out)
	leaf.SetErr(&out)
	err = leaf.RunE(leaf, rest)
	return out.String(), err
}

func TestProfileSecretSetStoresStdinValue(t *testing.T) {
	secretFixture(t)
	out, err := runSecretCmd(t, secretSentinel+"\n", "set", "p1", "MY_TOKEN")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, secretSentinel) {
		t.Fatalf("value in output: %s", out)
	}
	got, err := core.LoadProfileSecrets("p1")
	if err != nil {
		t.Fatal(err)
	}
	if got["MY_TOKEN"] != secretSentinel {
		t.Fatalf("stored %q, want the stdin value without newline", got["MY_TOKEN"])
	}
}

func TestProfileSecretSetKeepsOtherKeysAndEncodesUnsafe(t *testing.T) {
	secretFixture(t)
	dir, _ := core.GetProfileDir("p1")
	if err := os.WriteFile(filepath.Join(dir, "secrets.env"), []byte("# keep\nOTHER=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	val := `has space "q" $x # ` + secretSentinel
	if _, err := runSecretCmd(t, val, "set", "p1", "MY_TOKEN"); err != nil {
		t.Fatal(err)
	}
	got, _ := core.LoadProfileSecrets("p1")
	if got["MY_TOKEN"] != val || got["OTHER"] != "1" {
		t.Fatalf("read back %v", got)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "secrets.env"))
	if !strings.HasPrefix(string(raw), "# keep\n") {
		t.Fatalf("layout not preserved:\n%s", raw)
	}
}

func TestProfileSecretSetRefusals(t *testing.T) {
	secretFixture(t)
	for name, c := range map[string]struct {
		stdin string
		args  []string
	}{
		"empty stdin":     {"", []string{"set", "p1", "N"}},
		"only newline":    {"\n", []string{"set", "p1", "N"}},
		"unknown profile": {secretSentinel, []string{"set", "nope", "N"}},
		"bad name":        {secretSentinel, []string{"set", "p1", "bad name"}},
	} {
		out, err := runSecretCmd(t, c.stdin, c.args...)
		if err == nil {
			t.Errorf("%s: want error", name)
		}
		if strings.Contains(out, secretSentinel) || (err != nil && strings.Contains(err.Error(), secretSentinel)) {
			t.Errorf("%s: value leaked", name)
		}
	}
	if got, _ := core.LoadProfileSecrets("p1"); len(got) != 0 {
		t.Fatalf("something stored: %v", got)
	}
}

func TestProfileSecretSetReadOnlyBackendRefused(t *testing.T) {
	secretFixture(t)
	cfg := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "aps")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "config.yaml"), []byte("secrets:\n  backend: env\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := runSecretCmd(t, secretSentinel, "set", "p1", "MY_TOKEN")
	if err == nil {
		t.Fatal("env backend accepted a write")
	}
	if strings.Contains(err.Error(), secretSentinel) {
		t.Fatalf("value in error: %v", err)
	}
	dir, _ := core.GetProfileDir("p1")
	if raw, _ := os.ReadFile(filepath.Join(dir, "secrets.env")); strings.Contains(string(raw), "MY_TOKEN=") {
		t.Fatal("file written despite env backend")
	}
}

func TestProfileSecretListAndDelete(t *testing.T) {
	secretFixture(t)
	for _, n := range []string{"B_KEY", "A_KEY"} {
		if _, err := runSecretCmd(t, secretSentinel, "set", "p1", n); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runSecretCmd(t, "", "list", "p1")
	if err != nil {
		t.Fatal(err)
	}
	if out != "A_KEY\nB_KEY\n" {
		t.Fatalf("list = %q", out)
	}
	if _, err := runSecretCmd(t, "", "delete", "p1", "A_KEY"); err != nil {
		t.Fatal(err)
	}
	if _, err := runSecretCmd(t, "", "delete", "p1", "A_KEY"); err != nil {
		t.Fatalf("second delete not a no-op: %v", err)
	}
	out, _ = runSecretCmd(t, "", "list", "p1")
	if out != "B_KEY\n" {
		t.Fatalf("list after delete = %q", out)
	}
	if _, err := runSecretCmd(t, "", "list", "nope"); err == nil {
		t.Fatal("unknown profile listed")
	}
}

func createSecretProfile(t *testing.T, id string) {
	t.Helper()
	if err := core.CreateProfile(id, core.Profile{ID: id, DisplayName: id}); err != nil {
		t.Fatal(err)
	}
}

func stubSecretSources(t *testing.T, flag, env, user string) {
	t.Helper()
	prevFlag, prevEnv := profileFromFlag, profileFromEnv
	profileFromFlag = func() string { return flag }
	profileFromEnv = func() string { return env }
	t.Cleanup(func() { profileFromFlag, profileFromEnv = prevFlag, prevEnv })
	t.Setenv("USER", user)
	t.Setenv("USERNAME", "")
}

func TestProfileSecretProfileResolutionOrder(t *testing.T) {
	secretFixture(t)
	for _, id := range []string{"fromflag", "fromenv", "fromuser", "positional"} {
		createSecretProfile(t, id)
	}
	cases := []struct {
		name            string
		flag, env, user string
		args            []string
		want            string
	}{
		{"positional wins", "fromflag", "fromenv", "fromuser", []string{"set", "positional", "N"}, "positional"},
		{"flag wins", "fromflag", "fromenv", "fromuser", []string{"set", "N"}, "fromflag"},
		{"env next", "", "fromenv", "fromuser", []string{"set", "N"}, "fromenv"},
		{"user last", "", "", "fromuser", []string{"set", "N"}, "fromuser"},
	}
	for _, c := range cases {
		stubSecretSources(t, c.flag, c.env, c.user)
		if _, err := runSecretCmd(t, secretSentinel, c.args...); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got, _ := core.LoadProfileSecrets(c.want)
		if got["N"] != secretSentinel {
			t.Errorf("%s: not stored on %s", c.name, c.want)
		}
		if err := func() error { _, e := runSecretCmd(t, "", "delete", c.want, "N"); return e }(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProfileSecretUnresolvedProfileNamesSource(t *testing.T) {
	secretFixture(t)
	for name, c := range map[string]struct {
		flag, env, user string
		args            []string
		wantInMsg       string
	}{
		"user":       {"", "", "nobody", []string{"list"}, "$USER"},
		"env":        {"", "ghost", "nobody", []string{"list"}, "APS_PROFILE"},
		"flag":       {"ghost", "", "", []string{"list"}, "--profile"},
		"positional": {"", "", "", []string{"list", "ghost"}, "argument"},
	} {
		stubSecretSources(t, c.flag, c.env, c.user)
		_, err := runSecretCmd(t, "", c.args...)
		if err == nil || !strings.Contains(err.Error(), c.wantInMsg) {
			t.Errorf("%s: err = %v, want mention of %s", name, err, c.wantInMsg)
			continue
		}
		var oe *output.Error
		if !errors.As(err, &oe) || oe.ExitCode != 2 || !strings.Contains(oe.SuggestedFix, "APS_PROFILE") {
			t.Errorf("%s: not a usage error with a fix: %#v", name, err)
		}
	}
	if profiles, _ := core.ListProfiles(); len(profiles) != 1 {
		t.Fatalf("a profile was created implicitly: %v", profiles)
	}
}

func TestProfileSecretHelpStatesOrder(t *testing.T) {
	for _, c := range []*cobra.Command{profileSecretSetCmd, profileSecretDeleteCmd, profileSecretListCmd} {
		for _, w := range []string{"--profile", "APS_PROFILE", "$USER"} {
			if !strings.Contains(c.Long, w) {
				t.Errorf("%s help lacks %s", c.Name(), w)
			}
		}
	}
}
