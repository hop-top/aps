package identity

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

func run(t *testing.T, profile string, args ...string) (string, string, error) {
	t.Helper()
	vp := viper.New()
	vp.Set("profile", profile)
	globals.SetViper(vp)
	t.Cleanup(func() { globals.SetViper(nil) })

	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("format", "", "")
	root.AddCommand(NewIdentityCmd())
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"identity"}, args...))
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

func TestIdentityStructuredFormats(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			t.Setenv("APS_DATA_PATH", t.TempDir())
			if err := core.CreateProfile("alice", core.Profile{DisplayName: "alice"}); err != nil {
				t.Fatal(err)
			}

			out, _, err := run(t, "alice", "init", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m := decode(t, format, out)
			did, _ := m["did"].(string)
			if m["profile"] != "alice" || !strings.HasPrefix(did, "did:key:") || m["key_path"] == "" {
				t.Fatalf("init doc = %v", m)
			}
			if strings.Contains(out, "PRIVATE") {
				t.Errorf("init output carries key material: %q", out)
			}

			out, _, err = run(t, "alice", "show", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decode(t, format, out)
			if m["did"] != did {
				t.Errorf("show did = %v, want %s", m["did"], did)
			}
			if l, ok := m["badges"].([]any); !ok || len(l) != 0 {
				t.Errorf("badges = %#v, want []", m["badges"])
			}
			dd, ok := m["did_document"].(map[string]any)
			if !ok || dd["id"] != did {
				t.Errorf("did_document = %#v", m["did_document"])
			}
			if _, ok := dd["verificationMethod"]; !ok {
				t.Errorf("did_document keeps json field names, got %v", dd)
			}

			out, _, err = run(t, "", "verify", did, "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decode(t, format, out)
			if m["did"] != did || m["resolved"] != true || m["did_document"] == nil {
				t.Errorf("verify doc = %v", m)
			}

			out, _, err = run(t, "alice", "badge", "issue", "--capability", "billing", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decode(t, format, out)
			path, _ := m["badge_path"].(string)
			if m["capability"] != "billing" || m["issuer"] != did || path == "" {
				t.Fatalf("badge issue doc = %v", m)
			}

			out, _, err = run(t, "", "badge", "verify", path, "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decode(t, format, out)
			if m["valid"] != true || m["capability"] != "billing" || m["badge"] != path {
				t.Errorf("badge verify doc = %v", m)
			}
		})
	}
}

func TestIdentityHumanOutputUnchanged(t *testing.T) {
	t.Setenv("APS_DATA_PATH", t.TempDir())
	if err := core.CreateProfile("alice", core.Profile{DisplayName: "alice"}); err != nil {
		t.Fatal(err)
	}
	out, _, err := run(t, "alice", "init")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "Identity initialized for profile: alice\nDID:      did:key:") || !strings.Contains(out, "\nKey path: ") {
		t.Errorf("human init output = %q", out)
	}
	out, _, _ = run(t, "alice", "show")
	if !strings.HasPrefix(out, "Profile:  alice\nDID:      did:key:") || !strings.Contains(out, "\nDID Document:\n{") {
		t.Errorf("human show output = %q", out)
	}
}
