package policy

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
)

// run executes `aps policy <args>` under a root carrying the persistent
// --format flag, with the --workspace/--profile globals set.
func run(t *testing.T, ws, profile string, args ...string) (string, string, error) {
	t.Helper()
	vp := viper.New()
	vp.Set("workspace", ws)
	vp.Set("profile", profile)
	globals.SetViper(vp)
	t.Cleanup(func() { globals.SetViper(nil) })

	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("format", "", "")
	root.AddCommand(NewPolicyCmd())
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"policy"}, args...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

func decode(t *testing.T, format, out string) map[string]any {
	t.Helper()
	var m map[string]any
	var err error
	if format == "json" {
		err = json.Unmarshal([]byte(out), &m)
	} else {
		err = yaml.Unmarshal([]byte(out), &m)
	}
	if err != nil {
		t.Fatalf("stdout is not one %s document: %v\n%q", format, err, out)
	}
	return m
}

func TestPolicyStructuredFormats(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			t.Setenv("APS_DATA_PATH", t.TempDir())
			if err := core.CreateProfile("alice", core.Profile{DisplayName: "alice"}); err != nil {
				t.Fatal(err)
			}
			// list: empty policy keeps empty lists as [].
			out, _, err := run(t, "ws1", "", "list", "ws1", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m := decode(t, format, out)
			if m["workspace_id"] != "ws1" || m["mode"] != "allow-all" {
				t.Errorf("list doc = %v", m)
			}
			for _, k := range []string{"allow_devices", "deny_devices"} {
				if l, ok := m[k].([]any); !ok || len(l) != 0 {
					t.Errorf("list %s = %#v, want []", k, m[k])
				}
			}

			// set: one document, notes on stderr only.
			out, errb, err := run(t, "ws1", "", "set", "--mode", "allow-list", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decode(t, format, out)
			if m["mode"] != "allow-list" {
				t.Errorf("set doc = %v", m)
			}
			if !strings.Contains(errb, "allow-list mode with no allowed devices") {
				t.Errorf("warning must go to stderr, got %q", errb)
			}
			out, _, err = run(t, "ws1", "", "set", "--add-allow", "d1,d2", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			if l, _ := decode(t, format, out)["allow_devices"].([]any); len(l) != 2 {
				t.Errorf("allow_devices = %v", l)
			}

			// show: policy + linked_devices.
			out, _, err = run(t, "ws1", "", "show", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decode(t, format, out)
			pol, ok := m["policy"].(map[string]any)
			if !ok || pol["mode"] != "allow-list" {
				t.Errorf("show doc = %v", m)
			}
			if _, ok := m["linked_devices"]; !ok {
				t.Errorf("show doc lacks linked_devices: %v", m)
			}

			// trust show (unconfigured) then set then show.
			out, _, err = run(t, "", "alice", "trust", "show", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decode(t, format, out)
			if m["profile"] != "alice" || m["configured"] != false {
				t.Errorf("trust show = %v", m)
			}
			if l, ok := m["allowed_issuers"].([]any); !ok || len(l) != 0 {
				t.Errorf("allowed_issuers = %#v, want []", m["allowed_issuers"])
			}
			out, _, err = run(t, "", "alice", "trust", "set", "--require-identity", "--allowed-issuers", "did:key:a", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decode(t, format, out)
			if m["configured"] != true || m["require_identity"] != true {
				t.Errorf("trust set = %v", m)
			}
			out, _, _ = run(t, "", "alice", "trust", "show", "--format", format)
			if l, _ := decode(t, format, out)["allowed_issuers"].([]any); len(l) != 1 || l[0] != "did:key:a" {
				t.Errorf("trust show issuers = %v", l)
			}
		})
	}
}

func TestPolicyHumanOutputUnchanged(t *testing.T) {
	t.Setenv("APS_DATA_PATH", t.TempDir())
	out, _, err := run(t, "ws1", "", "set", "--mode", "deny-list", "--add-deny", "dx")
	if err != nil {
		t.Fatal(err)
	}
	want := "OK Policy updated for workspace 'ws1'\n  Mode: deny-list\n  Deny:  [dx]\n"
	if out != want {
		t.Errorf("human set output = %q, want %q", out, want)
	}
	out, _, _ = run(t, "ws1", "", "list", "ws1")
	for _, s := range []string{"Policies: ws1", "Mode", "deny-list", "Denied Devices", "dx"} {
		if !strings.Contains(out, s) {
			t.Errorf("human list lacks %q: %q", s, out)
		}
	}
}

func TestPolicyLegacyJSONFlag(t *testing.T) {
	t.Setenv("APS_DATA_PATH", t.TempDir())
	out, _, err := run(t, "ws1", "", "list", "ws1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if m := decode(t, "json", out); m["workspace_id"] != "ws1" {
		t.Errorf("--json doc = %v", m)
	}
}
