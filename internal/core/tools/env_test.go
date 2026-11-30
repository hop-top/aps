package tools

import (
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

func copyExe(t *testing.T, dst string) {
	t.Helper()
	in, err := os.Open(selfExe(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

// runProfileToolEnv runs a profile tool (a copy of the test binary with
// no script extension, so it is exec'd directly) that records
// FOO_API_KEY to a file and returns what it saw.
func runProfileToolEnv(t *testing.T, profileYAML string) string {
	t.Helper()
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
	name := "probe"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	copyExe(t, filepath.Join(pdir, "tools", name))
	out := filepath.Join(t.TempDir(), "seen")
	if err := ExecuteProfileTool("noor", name, helperArgs(out)); err != nil {
		t.Fatalf("ExecuteProfileTool: %v", err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestProfileTool_DropsCallerSecretByDefault(t *testing.T) {
	if got := runProfileToolEnv(t, "id: noor\n"); got != "FOO_API_KEY=[]" {
		t.Fatalf("got %q", got)
	}
}

func TestProfileTool_PassthroughHonoured(t *testing.T) {
	if got := runProfileToolEnv(t, "id: noor\nenv:\n  passthrough: [FOO_API_KEY]\n"); got != "FOO_API_KEY=[secret-value]" {
		t.Fatalf("got %q", got)
	}
}

func TestProfileTool_InheritAllHonoured(t *testing.T) {
	if got := runProfileToolEnv(t, "id: noor\nenv:\n  inherit: all\n"); got != "FOO_API_KEY=[secret-value]" {
		t.Fatalf("got %q", got)
	}
}
