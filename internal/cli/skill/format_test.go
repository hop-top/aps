package skill

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func runSkill(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("format", "", "Output format")
	root.AddCommand(NewSkillCmd())
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"skill"}, args...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

func decodeDoc(t *testing.T, format, out string) map[string]any {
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

// writeSkill creates a minimal valid skill directory.
func writeSkill(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	md := "---\nname: " + name + "\ndescription: Does a thing.\nmetadata:\n  team: ops\n---\n\nBody text.\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "run.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSkillStructuredFormats(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			t.Setenv("APS_DATA_PATH", t.TempDir())
			home := t.TempDir()
			t.Setenv("HOME", home)
			src := writeSkill(t, "demo-skill")

			out, _, err := runSkill(t, "validate", src, "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m := decodeDoc(t, format, out)
			if m["valid"] != true || m["name"] != "demo-skill" || m["error"] != "" {
				t.Errorf("validate doc = %v", m)
			}

			out, _, err = runSkill(t, "install", src, "--global", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decodeDoc(t, format, out)
			if m["installed"] != true || m["name"] != "demo-skill" || m["scope"] != "global" || m["path"] == "" {
				t.Errorf("install doc = %v", m)
			}

			out, _, err = runSkill(t, "show", "demo-skill", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decodeDoc(t, format, out)
			if m["name"] != "demo-skill" || m["description"] != "Does a thing." || m["instructions"] != "Body text." {
				t.Errorf("show doc = %v", m)
			}
			if sc, _ := m["scripts"].([]any); len(sc) != 1 || sc[0] != "run.sh" {
				t.Errorf("scripts = %v", m["scripts"])
			}
			if refs, ok := m["references"].([]any); !ok || len(refs) != 0 {
				t.Errorf("references = %#v, want []", m["references"])
			}
			if md, _ := m["metadata"].(map[string]any); md["team"] != "ops" {
				t.Errorf("metadata = %v", m["metadata"])
			}

			// suggest: empty then populated, both a document.
			out, _, err = runSkill(t, "suggest", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			if l, ok := decodeDoc(t, format, out)["suggestions"].([]any); !ok || len(l) != 0 {
				t.Errorf("suggestions = %#v, want []", l)
			}
			if err := os.MkdirAll(filepath.Join(home, ".claude", "skills"), 0o755); err != nil {
				t.Fatal(err)
			}
			out, _, _ = runSkill(t, "suggest", "--format", format)
			if l, _ := decodeDoc(t, format, out)["suggestions"].([]any); len(l) == 0 {
				t.Errorf("populated suggestions empty: %q", out)
			}
		})
	}
}

// An invalid skill under a structured format: stdout is one document
// (valid=false), not the human "Invalid skill" line; the command still
// fails.
func TestSkillValidateInvalidStructured(t *testing.T) {
	t.Setenv("APS_DATA_PATH", t.TempDir())
	empty := t.TempDir()

	out, _, err := runSkill(t, "validate", empty, "--format", "json")
	if err == nil {
		t.Fatal("want error for invalid skill")
	}
	m := decodeDoc(t, "json", out)
	if m["valid"] != false || m["error"] == "" {
		t.Errorf("invalid doc = %v", m)
	}

	out, _, err = runSkill(t, "validate", empty)
	if err == nil || !strings.HasPrefix(out, "✗ Invalid skill: ") {
		t.Errorf("human invalid output = %q err=%v", out, err)
	}
}

func TestSkillHumanOutputUnchanged(t *testing.T) {
	t.Setenv("APS_DATA_PATH", t.TempDir())
	src := writeSkill(t, "demo-skill")
	out, _, err := runSkill(t, "validate", src)
	if err != nil {
		t.Fatal(err)
	}
	if want := "✓ Valid Agent Skill\n  Name:        demo-skill\n  Description: Does a thing.\n"; out != want {
		t.Errorf("validate = %q, want %q", out, want)
	}
	if _, _, err := runSkill(t, "install", src, "--global"); err != nil {
		t.Fatal(err)
	}
	out, _, _ = runSkill(t, "show", "demo-skill")
	for _, s := range []string{"Name:          demo-skill\n", "Metadata:\n  team: ops\n", "\nScripts:\n  • run.sh\n", "\nInstructions (preview):\nBody text.\n"} {
		if !strings.Contains(out, s) {
			t.Errorf("show lacks %q: %q", s, out)
		}
	}
}
