package prompt

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/huh"
	"hop.top/kit/go/console/output"
)

func setTTY(t *testing.T, on bool) {
	t.Helper()
	prev := StdinIsTerminal
	StdinIsTerminal = func() bool { return on }
	t.Cleanup(func() { StdinIsTerminal = prev })
}

func wantUsage(t *testing.T, err error, mention string) {
	t.Helper()
	var oe *output.Error
	if !errors.As(err, &oe) {
		t.Fatalf("err = %v (%T), want *output.Error", err, err)
	}
	if oe.Code != output.CodeUsage || oe.ExitCode != 2 {
		t.Errorf("envelope = %s/%d, want USAGE/2", oe.Code, oe.ExitCode)
	}
	if !strings.Contains(oe.Message, mention) || strings.Contains(oe.Message, "huh") {
		t.Errorf("message = %q, want it to name %q and not leak the prompt library", oe.Message, mention)
	}
}

func TestRequireWithoutTerminalIsUsageError(t *testing.T) {
	setTTY(t, false)
	wantUsage(t, Require("--force"), "--force")
}

func TestRequireWithTerminalPasses(t *testing.T) {
	setTTY(t, true)
	if err := Require("--force"); err != nil {
		t.Fatalf("Require on a terminal = %v, want nil", err)
	}
}

func TestConfirmWithoutTerminalNeverPrompts(t *testing.T) {
	setTTY(t, false)
	ok, err := Confirm("Delete it?", "--force")
	if ok {
		t.Error("Confirm returned true without a terminal")
	}
	wantUsage(t, err, "--force")
}

func TestSelectWithoutTerminalNeverPrompts(t *testing.T) {
	setTTY(t, false)
	v := ""
	err := Select("Pick", "--type",
		[]huh.Option[string]{huh.NewOption("a", "a")}, &v)
	wantUsage(t, err, "--type")
	if v != "" {
		t.Errorf("value = %q, want untouched", v)
	}
}
