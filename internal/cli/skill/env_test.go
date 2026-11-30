package skill

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestHelperProcess is not a test: the env tests re-exec the test binary
// to run it as the child whose env they inspect. It only acts when args
// after "--" are present: first the output file, then env var names; it
// writes "NAME=[value]" per name and exits.
func TestHelperProcess(_ *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 {
		return
	}
	out, names := os.Args[i+1], os.Args[i+2:]
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "%s=[%s]", n, os.Getenv(n))
	}
	if err := os.WriteFile(out, []byte(b.String()), 0o644); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// helperArgs are the args that make the re-exec'd test binary run
// TestHelperProcess and record FOO_API_KEY to out.
func helperArgs(out string) []string {
	return []string{"-test.run=^TestHelperProcess$", "--", out, "FOO_API_KEY"}
}

func selfExe(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// runEnvScript runs a skill script (a copy of the test binary with no
// script extension) under a profile whose profile.yaml is profileYAML
// ("" = no profile file) and returns the FOO_API_KEY it saw.
func runEnvScript(t *testing.T, profileYAML string) string {
	t.Helper()
	dataDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", dataDir)
	t.Setenv("FOO_API_KEY", "secret-value")
	name := "probe"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	writeSkillFixture(t, dataDir, "noor", "runner", nil)
	dst := filepath.Join(dataDir, "profiles", "noor", "skills", "runner", "scripts", name)
	in, err := os.Open(selfExe(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(f, in); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if profileYAML != "" {
		p := filepath.Join(dataDir, "profiles", "noor", "profile.yaml")
		if err := os.WriteFile(p, []byte(profileYAML), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "seen")
	args := append([]string{"runner", name}, helperArgs(out)...)
	var stdout, stderr bytes.Buffer
	if err := runSkillScript(context.Background(), "noor", args, 1, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("runSkillScript: %v (stderr=%q)", err, stderr.String())
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSkillScript_DropsCallerSecretByDefault(t *testing.T) {
	if got := runEnvScript(t, "id: noor\ndisplay_name: Noor\n"); got != "FOO_API_KEY=[]" {
		t.Fatalf("got %q", got)
	}
}

func TestSkillScript_NoProfileFileDropsSecret(t *testing.T) {
	if got := runEnvScript(t, ""); got != "FOO_API_KEY=[]" {
		t.Fatalf("got %q", got)
	}
}

func TestSkillScript_PassthroughHonoured(t *testing.T) {
	got := runEnvScript(t, "id: noor\nenv:\n  passthrough: [FOO_API_KEY]\n")
	if got != "FOO_API_KEY=[secret-value]" {
		t.Fatalf("got %q", got)
	}
}

func TestSkillScript_InheritAllHonoured(t *testing.T) {
	got := runEnvScript(t, "id: noor\nenv:\n  inherit: all\n")
	if got != "FOO_API_KEY=[secret-value]" {
		t.Fatalf("got %q", got)
	}
}
