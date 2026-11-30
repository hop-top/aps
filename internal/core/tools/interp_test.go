package tools

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"hop.top/aps/internal/core/interp"
)

func swapInterp(t *testing.T, lp func(string) (string, error)) {
	t.Helper()
	old := interp.Default
	interp.Default.LookPath = lp
	interp.Default.Stat = func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	t.Cleanup(func() { interp.Default = old })
}

func writeTool(t *testing.T, name, body string) {
	t.Helper()
	dataDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", dataDir)
	dir := filepath.Join(dataDir, "profiles", "noor", "tools")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestExecuteProfileTool_MissingInterpreterError(t *testing.T) {
	swapInterp(t, func(string) (string, error) { return "", errors.New("nope") })
	for _, ext := range []string{".py", ".sh", ".js", ".bash", ".cjs", ".mjs"} {
		writeTool(t, "t"+ext, "x")
		err := ExecuteProfileTool("noor", "t"+ext, nil)
		if err == nil {
			t.Fatalf("%s: want error", ext)
		}
		if !strings.Contains(err.Error(), ext) || !strings.Contains(err.Error(), "install") {
			t.Errorf("%s: error not actionable: %v", ext, err)
		}
	}
}

func TestExecuteProfileTool_UsesSharedResolver(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a posix sh")
	}
	sh, err := execLookSh()
	if err != nil {
		t.Skip("no sh")
	}
	// python3 absent, python resolves: the fallback must reach the call site.
	swapInterp(t, func(n string) (string, error) {
		if n == "python" {
			return sh, nil
		}
		return "", errors.New("nope")
	})
	out := filepath.Join(t.TempDir(), "seen")
	writeTool(t, "probe.py", "printf ran > \"$1\"\n")
	if err := ExecuteProfileTool("noor", "probe.py", []string{out}); err != nil {
		t.Fatalf("ExecuteProfileTool: %v", err)
	}
	if b, _ := os.ReadFile(out); string(b) != "ran" {
		t.Fatalf("seen=%q", b)
	}
}
