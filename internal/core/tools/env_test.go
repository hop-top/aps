package tools

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// runProfileToolEnv runs a profile tool that records FOO_API_KEY to a
// file and returns what it saw.
func runProfileToolEnv(t *testing.T, profileYAML string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		// .sh profile tools run through /bin/sh, which Windows does not have.
		t.Skip("profile .sh tools need /bin/sh")
	}
	dataDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", dataDir)
	t.Setenv("FOO_API_KEY", "secret-value")
	pdir := filepath.Join(dataDir, "profiles", "noor")
	if err := os.MkdirAll(filepath.Join(pdir, "tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pdir, "profile.yaml"), []byte(profileYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "seen")
	script := "#!/bin/sh\nprintf 'key=[%s]' \"$FOO_API_KEY\" > \"$1\"\n"
	if err := os.WriteFile(filepath.Join(pdir, "tools", "probe.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ExecuteProfileTool("noor", "probe.sh", []string{out}); err != nil {
		t.Fatalf("ExecuteProfileTool: %v", err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestProfileTool_DropsCallerSecretByDefault(t *testing.T) {
	if got := runProfileToolEnv(t, "id: noor\n"); got != "key=[]" {
		t.Fatalf("got %q", got)
	}
}

func TestProfileTool_PassthroughHonoured(t *testing.T) {
	if got := runProfileToolEnv(t, "id: noor\nenv:\n  passthrough: [FOO_API_KEY]\n"); got != "key=[secret-value]" {
		t.Fatalf("got %q", got)
	}
}

func TestProfileTool_InheritAllHonoured(t *testing.T) {
	if got := runProfileToolEnv(t, "id: noor\nenv:\n  inherit: all\n"); got != "key=[secret-value]" {
		t.Fatalf("got %q", got)
	}
}
