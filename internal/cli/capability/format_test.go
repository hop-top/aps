package capability

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"hop.top/aps/internal/core"
)

func isolateStore(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("APS_DATA_PATH", filepath.Join(dir, "data"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "xdata"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("HOME", filepath.Join(dir, "home"))
}

// runCap runs `aps capability <args>` in-process under a root that
// carries the persistent --format flag kit registers in the binary.
func runCap(t *testing.T, format string, args ...string) (string, string, error) {
	t.Helper()
	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("format", "", "output format")
	root.AddCommand(NewCapabilityCmd())
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	full := append([]string{"capability"}, args...)
	if format != "" {
		full = append(full, "--format", format)
	}
	root.SetArgs(full)
	err := root.Execute()
	return out.String(), errb.String(), err
}

func decodeMap(t *testing.T, format, out string) map[string]any {
	t.Helper()
	var doc map[string]any
	var err error
	switch format {
	case "json":
		err = json.Unmarshal([]byte(out), &doc)
	case "yaml":
		err = yaml.Unmarshal([]byte(out), &doc)
	}
	if err != nil || doc == nil {
		t.Fatalf("stdout is not one %s object: %v\n%s", format, err, out)
	}
	return doc
}

func TestCapabilityVerbsRenderStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			isolateStore(t)
			if err := core.CreateProfile("alpha", core.Profile{ID: "alpha", DisplayName: "alpha"}); err != nil {
				t.Fatal(err)
			}

			// install
			out, _, err := runCap(t, format, "install", "src", "--name", "mytool")
			if err != nil {
				t.Fatalf("install: %v", err)
			}
			m := decodeMap(t, format, out)
			if m["name"] != "mytool" || m["source"] != "external" || m["installed"] != true {
				t.Errorf("install doc = %v", m)
			}

			// show (external + builtin)
			out, _, err = runCap(t, format, "show", "mytool")
			if err != nil {
				t.Fatalf("show: %v", err)
			}
			m = decodeMap(t, format, out)
			if m["name"] != "mytool" || m["source"] != "external" || m["type"] != "managed" || m["origin"] != "src" {
				t.Errorf("show doc = %v", m)
			}
			out, _, err = runCap(t, format, "show", "a2a")
			if err != nil {
				t.Fatalf("show builtin: %v", err)
			}
			if m = decodeMap(t, format, out); m["name"] != "a2a" || m["source"] != "builtin" {
				t.Errorf("show builtin doc = %v", m)
			}

			// enable / enable again / disable
			out, _, err = runCap(t, format, "enable", "alpha", "mytool")
			if err != nil {
				t.Fatalf("enable: %v", err)
			}
			m = decodeMap(t, format, out)
			if m["profile"] != "alpha" || m["capability"] != "mytool" || m["enabled"] != true || m["changed"] != true {
				t.Errorf("enable doc = %v", m)
			}
			out, _, _ = runCap(t, format, "enable", "alpha", "mytool")
			if m = decodeMap(t, format, out); m["enabled"] != true || m["changed"] != false {
				t.Errorf("enable no-op doc = %v", m)
			}
			out, _, err = runCap(t, format, "disable", "alpha", "mytool")
			if err != nil {
				t.Fatalf("disable: %v", err)
			}
			m = decodeMap(t, format, out)
			if m["enabled"] != false || m["changed"] != true {
				t.Errorf("disable doc = %v", m)
			}

			// link
			target := filepath.Join(t.TempDir(), "linked")
			out, _, err = runCap(t, format, "link", "mytool", "--target", target)
			if err != nil {
				t.Fatalf("link: %v", err)
			}
			m = decodeMap(t, format, out)
			if m["name"] != "mytool" || m["linked"] != true || m["target"] != target {
				t.Errorf("link doc = %v", m)
			}

			// delete: held back by the link, then forced
			out, errOut, err := runCap(t, format, "delete", "mytool")
			if err != nil {
				t.Fatalf("delete: %v", err)
			}
			m = decodeMap(t, format, out)
			if m["name"] != "mytool" || m["deleted"] != false || fmt.Sprint(m["links"]) != "1" {
				t.Errorf("held-back delete doc = %v", m)
			}
			if !strings.Contains(errOut, "active links") {
				t.Errorf("warning must go to stderr, got %q", errOut)
			}
			out, _, err = runCap(t, format, "delete", "mytool", "--force")
			if err != nil {
				t.Fatalf("delete --force: %v", err)
			}
			if m = decodeMap(t, format, out); m["deleted"] != true {
				t.Errorf("delete doc = %v", m)
			}

			// adopt
			src := filepath.Join(t.TempDir(), "dotfile")
			if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			out, _, err = runCap(t, format, "adopt", src, "--name", "adopted")
			if err != nil {
				t.Fatalf("adopt: %v", err)
			}
			m = decodeMap(t, format, out)
			if m["name"] != "adopted" || m["adopted"] != true {
				t.Errorf("adopt doc = %v", m)
			}
		})
	}
}

func TestCapabilityHumanOutputUnchanged(t *testing.T) {
	isolateStore(t)
	if err := core.CreateProfile("alpha", core.Profile{ID: "alpha", DisplayName: "alpha"}); err != nil {
		t.Fatal(err)
	}
	strip := func(s string) string {
		var b strings.Builder
		in := false
		for _, r := range s {
			switch {
			case r == 0x1b:
				in = true
			case in && r == 'm':
				in = false
			case !in:
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	out, _, err := runCap(t, "", "install", "src", "--name", "mytool")
	if err != nil || strip(out) != "Installed mytool\n" {
		t.Errorf("install human = %q, %v", out, err)
	}
	out, _, _ = runCap(t, "", "enable", "alpha", "mytool")
	if !strings.HasSuffix(strip(out), "Enabled mytool on alpha\n") || strings.Contains(out, "{") {
		t.Errorf("enable human = %q", out)
	}
	out, _, _ = runCap(t, "", "enable", "alpha", "mytool")
	if strip(out) != "'mytool' already enabled on 'alpha'\n" {
		t.Errorf("enable no-op human = %q", out)
	}
	out, _, _ = runCap(t, "", "show", "mytool")
	if !strings.Contains(strip(out), "Kind:        ") || strings.Contains(out, `"name"`) {
		t.Errorf("show human = %q", out)
	}
}
