package skill

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runEnvScript runs a skill script that prints FOO_API_KEY under a
// profile whose profile.yaml is profileYAML ("" = no profile file).
func runEnvScript(t *testing.T, profileYAML string) string {
	t.Helper()
	dataDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", dataDir)
	t.Setenv("FOO_API_KEY", "secret-value")
	writeSkillFixture(t, dataDir, "noor", "runner", map[string]string{
		"env.sh": "#!/bin/sh\nprintf 'key=[%s]' \"$FOO_API_KEY\"\n",
	})
	if profileYAML != "" {
		p := filepath.Join(dataDir, "profiles", "noor", "profile.yaml")
		if err := os.WriteFile(p, []byte(profileYAML), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	err := runSkillScript(context.Background(), "noor", []string{"runner", "env.sh"}, 1, strings.NewReader(""), &stdout, &stderr)
	if err != nil {
		t.Fatalf("runSkillScript: %v (stderr=%q)", err, stderr.String())
	}
	return stdout.String()
}

func TestSkillScript_DropsCallerSecretByDefault(t *testing.T) {
	if got := runEnvScript(t, "id: noor\ndisplay_name: Noor\n"); got != "key=[]" {
		t.Fatalf("got %q, want key=[]", got)
	}
}

func TestSkillScript_NoProfileFileDropsSecret(t *testing.T) {
	if got := runEnvScript(t, ""); got != "key=[]" {
		t.Fatalf("got %q, want key=[]", got)
	}
}

func TestSkillScript_PassthroughHonoured(t *testing.T) {
	got := runEnvScript(t, "id: noor\nenv:\n  passthrough: [FOO_API_KEY]\n")
	if got != "key=[secret-value]" {
		t.Fatalf("got %q", got)
	}
}

func TestSkillScript_InheritAllHonoured(t *testing.T) {
	got := runEnvScript(t, "id: noor\nenv:\n  inherit: all\n")
	if got != "key=[secret-value]" {
		t.Fatalf("got %q", got)
	}
}
