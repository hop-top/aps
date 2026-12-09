package adapter

import (
	"errors"
	"strings"
	"testing"

	"hop.top/aps/internal/cli/prompt"
	"hop.top/kit/go/console/output"
)

func noTerminal(t *testing.T) {
	t.Helper()
	prev := prompt.StdinIsTerminal
	prompt.StdinIsTerminal = func() bool { return false }
	t.Cleanup(func() { prompt.StdinIsTerminal = prev })
}

func wantUsageNaming(t *testing.T, err error, flag string) {
	t.Helper()
	var oe *output.Error
	if !errors.As(err, &oe) {
		t.Fatalf("err = %v (%T), want *output.Error", err, err)
	}
	if oe.Code != output.CodeUsage || oe.ExitCode != 2 {
		t.Errorf("envelope = %s/%d, want USAGE/2", oe.Code, oe.ExitCode)
	}
	if !strings.Contains(oe.Message, flag) || strings.Contains(oe.Message, "huh") {
		t.Errorf("message = %q, want it to name %q", oe.Message, flag)
	}
}

// detach without --force off a terminal fails with a usage error and the
// device stays attached.
func TestDetachWithoutTerminalNeedsForce(t *testing.T) {
	formatEnv(t, "json", map[string]any{"workspace": "ws-1"})
	noTerminal(t)
	if _, err := runLeaf(t, newAttachCmd(), "dev-1", "--role", "viewer"); err != nil {
		t.Fatalf("attach: %v", err)
	}

	out, err := runLeaf(t, newDetachCmd(), "dev-1")
	wantUsageNaming(t, err, "--force")
	if out != "" {
		t.Errorf("stdout = %q, want empty", out)
	}

	out, err = runLeaf(t, newPresenceCmd())
	if err != nil {
		t.Fatalf("presence: %v", err)
	}
	rows, ok := decodeDoc(t, "json", out).([]any)
	if !ok || len(rows) != 1 || asMap(t, rows[0])["device_id"] != "dev-1" {
		t.Errorf("device must stay attached after a refused detach, presence = %q", out)
	}
}

// create without --type would open a select; off a terminal it must name
// --type instead.
func TestCreateWithoutTerminalNeedsType(t *testing.T) {
	formatEnv(t, "json", nil)
	noTerminal(t)
	out, err := runLeaf(t, newCreateCmd(), "x1")
	wantUsageNaming(t, err, "--type")
	if out != "" {
		t.Errorf("stdout = %q, want empty", out)
	}
}
