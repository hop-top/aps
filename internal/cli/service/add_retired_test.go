package service

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
)

func init() {
	// A retired pair of the tests' own: `service add` is generic over the
	// registry.
	core.RegisterServiceMigration("message", "fakeretired", func(svc *core.ServiceConfig) (*core.ServiceConfig, []string) {
		return svc, nil
	})
	core.RegisterServiceMigration("ticket", "fakealias", func(svc *core.ServiceConfig) (*core.ServiceConfig, []string) {
		return svc, nil
	})
}

// Adding a service of a retired adapter is refused with the migration hint,
// whether the adapter comes from --adapter or an alias, before anything is
// validated or written, and --dry-run does not get past it either.
func TestAddCmd_RetiredAdapterIsRefused(t *testing.T) {
	for name, args := range map[string][]string{
		"canonical": {"add", "old", "--type", "message", "--adapter", "fakeretired", "--profile", "p", "--default-action", "a"},
		"dry-run":   {"add", "old", "--type", "message", "--adapter", "fakeretired", "--profile", "p", "--dry-run"},
		// What was an alias of a retired adapter no longer resolves to a type.
		"former alias":        {"add", "old", "--type", "fakeretired", "--profile", "p"},
		"former ticket alias": {"add", "old", "--type", "fakealias", "--profile", "p"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", t.TempDir())
			t.Setenv("APS_DATA_PATH", "")
			cmd := newTestServiceCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs(args)

			err := cmd.Execute()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "fake")
			assert.Contains(t, err.Error(), "retired")
			assert.Contains(t, err.Error(), "aps migrate services")
			assert.Contains(t, err.Error(), "--uma-adapter")

			exists, existsErr := core.ServiceExists("old")
			require.NoError(t, existsErr)
			assert.False(t, exists, "a refused service is not persisted")
		})
	}
}

// The chat providers and the email ticket adapter that moved to uma are
// refused by name and by their former alias, with the command that moves
// existing services.
func TestAddCmd_RetiredChatProvidersAreRefused(t *testing.T) {
	for _, retired := range []struct{ typ, name string }{
		{"message", "telegram"}, {"message", "slack"}, {"message", "teams"}, {"message", "discord"}, {"ticket", "email"},
	} {
		for label, args := range map[string][]string{
			"alias":     {"add", "old", "--type", retired.name, "--profile", "p"},
			"canonical": {"add", "old", "--type", retired.typ, "--adapter", retired.name, "--profile", "p"},
		} {
			t.Run(retired.typ+"/"+retired.name+"/"+label, func(t *testing.T) {
				t.Setenv("XDG_DATA_HOME", t.TempDir())
				t.Setenv("APS_DATA_PATH", "")
				cmd := newTestServiceCmd()
				var out bytes.Buffer
				cmd.SetOut(&out)
				cmd.SetErr(&out)
				cmd.SetArgs(args)
				err := cmd.Execute()
				require.Error(t, err)
				assert.Contains(t, err.Error(), retired.typ+"/"+retired.name)
				assert.Contains(t, err.Error(), "aps migrate services")
			})
		}
	}
}
