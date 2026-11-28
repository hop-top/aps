package umabridge

import (
	"os"
	"testing"

	"hop.top/aps/internal/core"
)

// loadAgentMessagePolicyFromDisk is what a service reads at start: the
// profile and the aps configuration of the machine.
var loadAgentMessagePolicyFromDisk = core.LoadAgentMessagePolicy

// The tests build bridges for a profile named assistant; the profile and the
// configuration of whoever runs them must not decide what they see, so the
// policy is the built-in default unless a test installs another or reads
// files of its own (useDiskAgentPolicy).
func TestMain(m *testing.M) {
	core.LoadAgentMessagePolicy = func(id string) (core.AgentMessagePolicy, error) {
		return core.ResolveAgentMessagePolicy(&core.Profile{ID: id}, &core.Config{})
	}
	os.Exit(m.Run())
}

func useDiskAgentPolicy(t *testing.T) {
	t.Helper()
	previous := core.LoadAgentMessagePolicy
	core.LoadAgentMessagePolicy = loadAgentMessagePolicyFromDisk
	t.Cleanup(func() { core.LoadAgentMessagePolicy = previous })
}
