package bundle

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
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
	t.Setenv("EDITOR", "true")
}

// runBundle runs `aps bundle <args>` in-process under a root that
// carries the persistent --format flag kit registers in the binary.
func runBundle(t *testing.T, format string, args ...string) (string, string, error) {
	t.Helper()
	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("format", "", "output format")
	root.PersistentFlags().Bool("dry-run", false, "preview side effects")
	root.AddCommand(NewBundleCmd())
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	full := append([]string{"bundle"}, args...)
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

func TestBundleVerbsRenderStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			isolateStore(t)

			out, _, err := runBundle(t, format, "create", "mine")
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			m := decodeMap(t, format, out)
			path, _ := m["path"].(string)
			if m["name"] != "mine" || m["source"] != "user" || m["created"] != true || !strings.HasSuffix(path, "mine.yaml") {
				t.Errorf("create doc = %v", m)
			}

			out, _, err = runBundle(t, format, "validate", path)
			if err != nil {
				t.Fatalf("validate: %v", err)
			}
			if m = decodeMap(t, format, out); m["file"] != path || m["valid"] != true {
				t.Errorf("validate doc = %v", m)
			}

			out, _, err = runBundle(t, format, "show", "mine")
			if err != nil {
				t.Fatalf("show: %v", err)
			}
			if m = decodeMap(t, format, out); m["name"] != "mine" || m["version"] != "1.0" {
				t.Errorf("show doc = %v", m)
			}

			// edit of a user bundle, then of a built-in (copied first;
			// the note goes to stderr).
			out, _, err = runBundle(t, format, "edit", "mine")
			if err != nil {
				t.Fatalf("edit: %v", err)
			}
			if m = decodeMap(t, format, out); m["name"] != "mine" || m["edited"] != true {
				t.Errorf("edit doc = %v", m)
			}
			out, errOut, err := runBundle(t, format, "edit", "developer")
			if err != nil {
				t.Fatalf("edit builtin: %v", err)
			}
			if m = decodeMap(t, format, out); m["copied_from_builtin"] != true {
				t.Errorf("edit builtin doc = %v", m)
			}
			if !strings.Contains(errOut, "copied to") {
				t.Errorf("note must go to stderr, got %q", errOut)
			}

			out, _, err = runBundle(t, format, "delete", "mine", "--force")
			if err != nil {
				t.Fatalf("delete: %v", err)
			}
			if m = decodeMap(t, format, out); m["name"] != "mine" || m["deleted"] != true {
				t.Errorf("delete doc = %v", m)
			}
		})
	}
}

func TestBundleShowJSONUsesYAMLKeys(t *testing.T) {
	isolateStore(t)
	out, _, err := runBundle(t, "json", "show", "developer")
	if err != nil {
		t.Fatal(err)
	}
	m := decodeMap(t, "json", out)
	if m["name"] != "developer" {
		t.Errorf("name = %v", m["name"])
	}
	if _, ok := m["Name"]; ok {
		t.Errorf("json carries Go field names: %v", m)
	}
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func plain(s string) string { return ansiRe.ReplaceAllString(s, "") }

func TestBundleHumanOutputUnchanged(t *testing.T) {
	isolateStore(t)
	out, _, err := runBundle(t, "", "create", "mine")
	out = plain(out)
	if err != nil || !strings.HasPrefix(out, "Created") || strings.Contains(out, "{") {
		t.Errorf("create human = %q, %v", out, err)
	}
	path := strings.TrimSpace(strings.TrimPrefix(out, "Created"))
	out, _, _ = runBundle(t, "", "validate", path)
	out = plain(out)
	if !strings.HasPrefix(out, "✓ ") || !strings.HasSuffix(out, " is valid\n") {
		t.Errorf("validate human = %q", out)
	}
	out, _, _ = runBundle(t, "", "show", "mine")
	if out != "name: mine\ndescription: \"\"\nversion: \"1.0\"\n" {
		t.Errorf("show human = %q", out)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	out, _, _ = runBundle(t, "", "delete", "mine", "--force")
	out = plain(out)
	if out != "Deleted bundle \"mine\"\n" {
		t.Errorf("delete human = %q", out)
	}
	out, errOut, _ := runBundle(t, "", "edit", "developer")
	out = plain(out)
	if !strings.Contains(out, "Note: built-in bundle \"developer\" copied to ") || errOut != "" {
		t.Errorf("edit human note on stdout expected: out=%q err=%q", out, errOut)
	}
}
