package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"hop.top/aps/internal/core"
)

// runProfileFmt runs one leaf command in-process under the given --format
// and returns what landed on stdout and stderr.
func runProfileFmt(t *testing.T, format string, cmd *cobra.Command, args ...string) (string, string, error) {
	t.Helper()
	prev := root.Viper.GetString("format")
	root.Viper.Set("format", format)
	var out, errb bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	cmd.SetContext(context.Background())
	t.Cleanup(func() {
		root.Viper.Set("format", prev)
		cmd.SetOut(nil)
		cmd.SetErr(nil)
	})
	err := cmd.RunE(cmd, args)
	// Another test in the package may already have wrapped this leaf with
	// kit's destructive-command gate; answer it with the token it names.
	if err != nil && strings.Contains(err.Error(), "--confirm-token=") {
		tok := err.Error()[strings.LastIndex(err.Error(), "--confirm-token=")+len("--confirm-token="):]
		if f := cmd.Flags().Lookup("confirm-token"); f != nil {
			_ = cmd.Flags().Set("confirm-token", strings.Fields(tok)[0])
			out.Reset()
			errb.Reset()
			err = cmd.RunE(cmd, args)
			_ = cmd.Flags().Set("confirm-token", f.DefValue)
		}
	}
	return out.String(), errb.String(), err
}

func setFlag(t *testing.T, cmd *cobra.Command, name, val string) {
	t.Helper()
	if err := cmd.Flags().Set(name, val); err != nil {
		t.Fatalf("set --%s: %v", name, err)
	}
	t.Cleanup(func() {
		f := cmd.Flags().Lookup(name)
		_ = cmd.Flags().Set(name, f.DefValue)
		f.Changed = false
	})
}

// decodeDoc parses stdout as one document of the format.
func decodeDoc(t *testing.T, format, out string) any {
	t.Helper()
	var doc any
	switch format {
	case "json":
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("stdout is not one JSON document: %v\n%s", err, out)
		}
	case "yaml":
		if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("stdout is not one YAML document: %v\n%s", err, out)
		}
	}
	return doc
}

func docMap(t *testing.T, format, out string) map[string]any {
	t.Helper()
	m, ok := decodeDoc(t, format, out).(map[string]any)
	if !ok {
		t.Fatalf("%s doc is not an object:\n%s", format, out)
	}
	return m
}

func seedProfile(t *testing.T, id string) {
	t.Helper()
	if err := core.CreateProfile(id, core.Profile{ID: id, DisplayName: id}); err != nil {
		t.Fatalf("seed profile %q: %v", id, err)
	}
}

// Each converted write verb returns one document under json and yaml.
func TestProfileWriteVerbsRenderStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			isolateAPSData(t)

			// create
			setFlag(t, profileCreateCmd, "display-name", "Alpha")
			out, _, err := runProfileFmt(t, format, profileCreateCmd, "alpha")
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			m := docMap(t, format, out)
			if m["id"] != "alpha" || m["display_name"] != "Alpha" {
				t.Errorf("create doc = %v", m)
			}

			// edit
			setFlag(t, profileEditCmd, "email", "a@example.com")
			out, _, err = runProfileFmt(t, format, profileEditCmd, "alpha")
			if err != nil {
				t.Fatalf("edit: %v", err)
			}
			m = docMap(t, format, out)
			if m["id"] != "alpha" || m["email"] != "a@example.com" {
				t.Errorf("edit doc = %v", m)
			}
			if f, _ := m["updated_fields"].([]any); len(f) != 1 || f[0] != "email" {
				t.Errorf("edit updated_fields = %v", m["updated_fields"])
			}

			// capability add / remove
			out, _, err = runProfileFmt(t, format, profileAddCapCmd, "alpha", "a2a")
			if err != nil {
				t.Fatalf("capability add: %v", err)
			}
			m = docMap(t, format, out)
			if m["id"] != "alpha" || m["capability"] != "a2a" || m["added"] != true {
				t.Errorf("capability add doc = %v", m)
			}
			out, _, err = runProfileFmt(t, format, profileRemoveCapCmd, "alpha", "a2a")
			if err != nil {
				t.Fatalf("capability remove: %v", err)
			}
			m = docMap(t, format, out)
			if m["id"] != "alpha" || m["capability"] != "a2a" || m["removed"] != true {
				t.Errorf("capability remove doc = %v", m)
			}

			// workspace set
			out, _, err = runProfileFmt(t, format, profileSetWorkspaceCmd, "alpha", "ws1")
			if err != nil {
				t.Fatalf("workspace set: %v", err)
			}
			m = docMap(t, format, out)
			ws, _ := m["workspace"].(map[string]any)
			if ws == nil || (ws["name"] != "ws1" && ws["Name"] != "ws1") {
				t.Errorf("workspace set doc = %v", m)
			}

			// status
			out, _, err = runProfileFmt(t, format, profileStatusCmd, "alpha")
			if err != nil {
				t.Fatalf("status: %v", err)
			}
			m = docMap(t, format, out)
			if m["id"] != "alpha" {
				t.Errorf("status doc = %v", m)
			}
			if b, ok := m["bundles"].([]any); !ok || len(b) != 0 {
				t.Errorf("status bundles = %v, want empty list", m["bundles"])
			}

			// trust
			out, _, err = runProfileFmt(t, format, profileTrustCmd, "alpha")
			if err != nil {
				t.Fatalf("trust: %v", err)
			}
			m = docMap(t, format, out)
			if _, ok := m["scores"].(map[string]any); !ok {
				t.Errorf("trust doc = %v", m)
			}

			// share + import
			bundlePath := filepath.Join(t.TempDir(), "alpha.aps-profile.yaml")
			setFlag(t, profileShareCmd, "out", bundlePath)
			out, _, err = runProfileFmt(t, format, profileShareCmd, "alpha")
			if err != nil {
				t.Fatalf("share: %v", err)
			}
			m = docMap(t, format, out)
			if m["id"] != "alpha" || m["path"] != bundlePath {
				t.Errorf("share doc = %v", m)
			}
			setFlag(t, profileImportCmd, "id", "beta")
			out, _, err = runProfileFmt(t, format, profileImportCmd, bundlePath)
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			m = docMap(t, format, out)
			if m["id"] != "beta" {
				t.Errorf("import doc = %v", m)
			}

			// export --out
			exportPath := filepath.Join(t.TempDir(), "alpha.yaml")
			setFlag(t, profileExportCmd, "out", exportPath)
			out, _, err = runProfileFmt(t, format, profileExportCmd, "alpha")
			if err != nil {
				t.Fatalf("export: %v", err)
			}
			m = docMap(t, format, out)
			if m["id"] != "alpha" || m["path"] != exportPath {
				t.Errorf("export doc = %v", m)
			}
			if _, err := os.Stat(exportPath); err != nil {
				t.Errorf("export file missing: %v", err)
			}

			// delete
			setFlag(t, profileDeleteCmd, "yes", "true")
			out, _, err = runProfileFmt(t, format, profileDeleteCmd, "beta")
			if err != nil {
				t.Fatalf("delete: %v", err)
			}
			m = docMap(t, format, out)
			if m["id"] != "beta" || m["deleted"] != true {
				t.Errorf("delete doc = %v", m)
			}
		})
	}
}

func TestProfileManifestImportRendersStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			isolateAPSData(t)
			path := filepath.Join(t.TempDir(), "AGENTS.md")
			md := "---\nname: Gamma\nslug: gamma\nskills: [a2a, no-such-skill]\n---\nbody\n"
			if err := os.WriteFile(path, []byte(md), 0o600); err != nil {
				t.Fatal(err)
			}
			out, errOut, err := runProfileFmt(t, format, profileImportCmd, path)
			if err != nil {
				t.Fatalf("manifest import: %v", err)
			}
			m := docMap(t, format, out)
			if m["id"] != "gamma" {
				t.Errorf("doc = %v", m)
			}
			if l, _ := m["linked_capabilities"].([]any); len(l) != 1 || l[0] != "a2a" {
				t.Errorf("linked_capabilities = %v", m["linked_capabilities"])
			}
			if !strings.Contains(errOut, "no-such-skill") {
				t.Errorf("skip warning must go to stderr, got %q", errOut)
			}
		})
	}
}

func TestProfileSecretVerbsRenderStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			secretFixture(t)

			list := func() []any {
				out, _, err := runProfileFmt(t, format, profileSecretListCmd, "p1")
				if err != nil {
					t.Fatal(err)
				}
				doc, ok := decodeDoc(t, format, out).([]any)
				if !ok {
					t.Fatalf("list doc is not a list:\n%s", out)
				}
				return doc
			}
			if got := list(); len(got) != 0 {
				t.Fatalf("empty list = %v, want []", got)
			}

			profileSecretSetCmd.SetIn(strings.NewReader(secretSentinel + "\n"))
			out, _, err := runProfileFmt(t, format, profileSecretSetCmd, "p1", "MY_TOKEN")
			profileSecretSetCmd.SetIn(nil)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out, secretSentinel) {
				t.Fatalf("secret value leaked: %s", out)
			}
			m := docMap(t, format, out)
			if m["profile"] != "p1" || m["name"] != "MY_TOKEN" || m["set"] != true {
				t.Errorf("set doc = %v", m)
			}

			got := list()
			if len(got) != 1 || got[0].(map[string]any)["name"] != "MY_TOKEN" {
				t.Errorf("list = %v", got)
			}

			out, _, err = runProfileFmt(t, format, profileSecretDeleteCmd, "p1", "MY_TOKEN")
			if err != nil {
				t.Fatal(err)
			}
			m = docMap(t, format, out)
			if m["profile"] != "p1" || m["name"] != "MY_TOKEN" || m["deleted"] != true {
				t.Errorf("delete doc = %v", m)
			}
		})
	}
}

// Human output is untouched by the structured work.
func TestProfileWriteVerbsHumanOutputUnchanged(t *testing.T) {
	isolateAPSData(t)
	cases := []struct {
		name string
		cmd  *cobra.Command
		args []string
		want string
	}{
		{"create", profileCreateCmd, []string{"h1"}, "Profile 'h1' created successfully.\n"},
		{"delete", profileDeleteCmd, []string{"h1"}, "Profile 'h1' deleted.\n"},
	}
	setFlag(t, profileDeleteCmd, "yes", "true")
	for _, c := range cases {
		out, _, err := runProfileFmt(t, "", c.cmd, c.args...)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if out != c.want {
			t.Errorf("%s: human output = %q, want %q", c.name, out, c.want)
		}
	}

	secretFixture(t)
	profileSecretSetCmd.SetIn(strings.NewReader("v\n"))
	out, _, _ := runProfileFmt(t, "", profileSecretSetCmd, "p1", "N")
	profileSecretSetCmd.SetIn(nil)
	if out != "secret N set for profile p1\n" {
		t.Errorf("secret set human = %q", out)
	}
	out, _, _ = runProfileFmt(t, "", profileSecretListCmd, "p1")
	if out != "N\n" {
		t.Errorf("secret list human = %q", out)
	}
}

func TestProfileStatusRendersBundles(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			isolateAPSData(t)
			p := core.Profile{ID: "sb", DisplayName: "sb", Capabilities: []string{"bundle:agntcy"}}
			if err := core.CreateProfile("sb", p); err != nil {
				t.Fatal(err)
			}
			out, _, err := runProfileFmt(t, format, profileStatusCmd, "sb")
			if err != nil {
				t.Fatal(err)
			}
			m := docMap(t, format, out)
			bs, _ := m["bundles"].([]any)
			if len(bs) != 1 {
				t.Fatalf("bundles = %v", m["bundles"])
			}
			first := bs[0].(map[string]any)
			if first["name"] != "agntcy" || first["resolved"] != true {
				t.Errorf("first bundle = %v", first)
			}
			if sc, _ := first["scope"].(map[string]any); sc == nil {
				t.Errorf("resolved bundle carries no scope: %v", first)
			}
			if k, _ := first["env_keys"].([]any); len(k) != 1 || k[0] != "AGNTCY_PROFILE_ID" {
				t.Errorf("env_keys = %v", first["env_keys"])
			}
		})
	}
}

func TestProfileStatusUnresolvedBundle(t *testing.T) {
	isolateAPSData(t)
	p := core.Profile{ID: "su", DisplayName: "su", Capabilities: []string{"bundle:no-such-bundle"}}
	if err := core.CreateProfile("su", p); err != nil {
		t.Fatal(err)
	}
	out, _, err := runProfileFmt(t, "json", profileStatusCmd, "su")
	if err != nil {
		t.Fatal(err)
	}
	bs, _ := docMap(t, "json", out)["bundles"].([]any)
	if len(bs) != 1 || bs[0].(map[string]any)["resolved"] != false {
		t.Errorf("bundles = %v", bs)
	}
}
