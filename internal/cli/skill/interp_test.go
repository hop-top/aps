package skill

import (
	"errors"
	"os"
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

func TestSkillScriptCommand_MissingInterpreterError(t *testing.T) {
	swapInterp(t, func(string) (string, error) { return "", errors.New("nope") })
	for _, name := range []string{"a.py", "a.sh", "a.bash", "a.js", "a.cjs", "a.mjs", "A.PY"} {
		_, _, err := skillScriptCommand(name, "/s/"+name, nil)
		if err == nil {
			t.Fatalf("%s: want error", name)
		}
		if !strings.Contains(err.Error(), "install") || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: error not actionable: %v", name, err)
		}
	}
}

func TestSkillScriptCommand_UsesSharedResolver(t *testing.T) {
	swapInterp(t, func(n string) (string, error) {
		if n == "py" {
			return "/w/py.exe", nil
		}
		return "", errors.New("nope")
	})
	prog, args, err := skillScriptCommand("a.PY", "/s/a.PY", []string{"x"})
	if err != nil {
		t.Fatal(err)
	}
	if prog != "/w/py.exe" || strings.Join(args, " ") != "-3 /s/a.PY x" {
		t.Fatalf("got %q %v", prog, args)
	}
	prog, args, err = skillScriptCommand("run", "/s/run", []string{"x"})
	if err != nil || prog != "/s/run" || len(args) != 1 || args[0] != "x" {
		t.Fatalf("direct: %q %v %v", prog, args, err)
	}
}
