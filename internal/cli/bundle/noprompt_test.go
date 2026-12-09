package bundle

import (
	"errors"
	"os"
	"strings"
	"testing"

	"hop.top/aps/internal/cli/prompt"
	"hop.top/kit/go/console/output"
)

// Without a terminal and without --force, delete must fail with a usage
// error naming --force and leave the bundle file in place.
func TestDeleteWithoutTerminalNeedsForce(t *testing.T) {
	isolateStore(t)
	prev := prompt.StdinIsTerminal
	prompt.StdinIsTerminal = func() bool { return false }
	t.Cleanup(func() { prompt.StdinIsTerminal = prev })

	out, _, err := runBundle(t, "json", "create", "mine")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	path, _ := decodeMap(t, "json", out)["path"].(string)

	out, _, err = runBundle(t, "json", "delete", "mine")
	var oe *output.Error
	if !errors.As(err, &oe) {
		t.Fatalf("err = %v (%T), want *output.Error", err, err)
	}
	if oe.Code != output.CodeUsage || oe.ExitCode != 2 {
		t.Errorf("envelope = %s/%d, want USAGE/2", oe.Code, oe.ExitCode)
	}
	if !strings.Contains(oe.Message, "--force") || strings.Contains(oe.Message, "huh") {
		t.Errorf("message = %q, want it to name --force", oe.Message)
	}
	if out != "" {
		t.Errorf("stdout = %q, want empty", out)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("bundle file must survive a refused delete: %v", err)
	}
}
