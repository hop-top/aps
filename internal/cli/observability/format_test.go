package observability

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"

	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
)

func runToggle(t *testing.T, args ...string) (string, error) {
	t.Helper()
	vp := viper.New()
	vp.Set("profile", "alice")
	globals.SetViper(vp)
	t.Cleanup(func() { globals.SetViper(nil) })

	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("format", "", "")
	root.PersistentFlags().String("profile", "alice", "")
	root.AddCommand(NewObservabilityCmd())
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(append([]string{"observability"}, args...))
	err := root.Execute()
	return out.String(), err
}

func decodeToggle(t *testing.T, format, out string) map[string]any {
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

func TestToggleStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			t.Setenv("APS_DATA_PATH", t.TempDir())
			if err := core.CreateProfile("alice", core.Profile{DisplayName: "alice"}); err != nil {
				t.Fatal(err)
			}
			out, err := runToggle(t, "toggle", "--enabled=on", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m := decodeToggle(t, format, out)
			if m["profile"] != "alice" || m["enabled"] != true {
				t.Errorf("enable doc = %v", m)
			}
			if m["exporter"] != "stdout" || fmt.Sprint(m["sampling_rate"]) != "1" {
				t.Errorf("enable doc lacks exporter/sampling: %v", m)
			}
			out, err = runToggle(t, "toggle", "--enabled=off", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decodeToggle(t, format, out)
			if m["profile"] != "alice" || m["enabled"] != false {
				t.Errorf("disable doc = %v", m)
			}
		})
	}
}

func TestToggleHumanUnchanged(t *testing.T) {
	t.Setenv("APS_DATA_PATH", t.TempDir())
	if err := core.CreateProfile("alice", core.Profile{DisplayName: "alice"}); err != nil {
		t.Fatal(err)
	}
	out, err := runToggle(t, "toggle", "--enabled=on")
	if err != nil {
		t.Fatal(err)
	}
	if out != "Observability enabled for profile: alice\nExporter: stdout\nSampling rate: 1.00\n" {
		t.Errorf("human enable = %q", out)
	}
	out, _ = runToggle(t, "toggle", "--enabled=off")
	if out != "Observability disabled for profile: alice\n" {
		t.Errorf("human disable = %q", out)
	}
}
