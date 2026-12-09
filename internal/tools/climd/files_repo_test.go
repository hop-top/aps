package main

import (
	"strings"
	"testing"
)

// The committed per-group files must match the live command tree; a new
// top-level command needs its stub (`make docs-gen` creates it).
func TestCommittedGroupFilesMatchCommandTree(t *testing.T) {
	probs := checkFiles(rootOrFail(t), "../../../docs/cli/commands")
	if len(probs) > 0 {
		t.Fatalf("docs/cli/commands out of step with the command tree:\n%s",
			strings.Join(probs, "\n"))
	}
}
