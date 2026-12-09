package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"

	coreadapter "hop.top/aps/internal/core/adapter"
)

const contactStubManifest = `api_version: v1
kind: adapter
name: contacts
type: messenger
strategy: script
env_prefix: CONTACT
config:
  backend: stub
  actions:
    - {name: show, script: "backends/{{backend}}/show.sh", input: [{name: id, required: true}]}
    - {name: find, script: "backends/{{backend}}/find.sh", input: [{name: query, required: true}]}
    - {name: add, script: "backends/{{backend}}/add.sh", input: [{name: email, required: true}]}
    - {name: delete, script: "backends/{{backend}}/delete.sh", input: [{name: id, required: true}]}
`

// installContactStub writes a contacts adapter whose scripts emit
// fixed output: JSON for show, vCard text for add, a JSON fragment for
// find, nothing for delete.
func installContactStub(t *testing.T) {
	t.Helper()
	t.Setenv("APS_DATA_PATH", t.TempDir())
	dir, err := coreadapter.GetGlobalAdapterPath("contacts")
	if err != nil {
		t.Fatal(err)
	}
	be := filepath.Join(dir, "backends", "stub")
	if err := os.MkdirAll(be, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.yaml"), []byte(contactStubManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	scripts := map[string]string{
		"show":   "echo '{\"id\":\"c1\",\"vcard\":\"FN:Ada\"}'",
		"find":   "echo '  {\"id\":\"c1\"},'",
		"add":    "printf 'BEGIN:VCARD\\nFN:Ada\\nEND:VCARD\\n'",
		"delete": "true",
	}
	for name, body := range scripts {
		path := filepath.Join(be, name+".sh")
		if err := os.WriteFile(path, []byte("#!/usr/bin/env bash\nset -e\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func runContact(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("format", "", "")
	root.AddCommand(newContactCmd())
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(append([]string{"contact"}, args...))
	err := root.Execute()
	return out.String(), err
}

func TestContactVerbsStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			installContactStub(t)

			out, err := runContact(t, "show", "c1", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m := decodeMisc(t, format, out)
			res, _ := m["result"].(map[string]any)
			if m["action"] != "show" || m["id"] != "c1" || res["vcard"] != "FN:Ada" {
				t.Errorf("show doc = %v", m)
			}

			out, err = runContact(t, "add", "ada@example.test", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decodeMisc(t, format, out)
			if m["action"] != "add" || m["result"] != "BEGIN:VCARD\nFN:Ada\nEND:VCARD" {
				t.Errorf("add doc = %v", m)
			}

			out, err = runContact(t, "find", "ada", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decodeMisc(t, format, out)
			if m["action"] != "find" || m["query"] != "ada" || m["result"] != `{"id":"c1"},` {
				t.Errorf("find doc = %v", m)
			}

			out, err = runContact(t, "delete", "c1", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decodeMisc(t, format, out)
			if _, has := m["result"]; m["action"] != "delete" || m["id"] != "c1" || has {
				t.Errorf("delete doc = %v", m)
			}
		})
	}
}

func TestContactHumanOutputUnchanged(t *testing.T) {
	installContactStub(t)
	out, err := runContact(t, "add", "ada@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if want := "BEGIN:VCARD\nFN:Ada\nEND:VCARD\n"; out != want {
		t.Errorf("human add output = %q, want %q", out, want)
	}
}
