package acp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"hop.top/aps/internal/core/envhygiene"
)

func waitTerminalOutput(t *testing.T, tm *TerminalManager, id string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		term, err := tm.GetTerminal(id)
		require.NoError(t, err)
		if term.State() == "exited" {
			out, err := tm.GetOutput(id)
			require.NoError(t, err)
			return strings.TrimSpace(out)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("terminal did not exit")
	return ""
}

func runEnvTerminal(t *testing.T, cfg envhygiene.Config) string {
	t.Helper()
	t.Setenv("FOO_API_KEY", "secret-value")
	tm := NewTerminalManager()
	term, err := tm.CreateTerminalWithEnv("sh", []string{"-c", `printf 'key=[%s]' "$FOO_API_KEY"`}, "", nil, cfg)
	require.NoError(t, err)
	return waitTerminalOutput(t, tm, term.ID)
}

func TestTerminal_DropsCallerSecretByDefault(t *testing.T) {
	require := require.New(t)
	require.Equal("key=[]", runEnvTerminal(t, envhygiene.Config{}))
}

func TestTerminal_CreateTerminalDefaultDropsSecret(t *testing.T) {
	t.Setenv("FOO_API_KEY", "secret-value")
	tm := NewTerminalManager()
	term, err := tm.CreateTerminal("sh", []string{"-c", `printf 'key=[%s]' "$FOO_API_KEY"`}, "", nil)
	require.NoError(t, err)
	require.Equal(t, "key=[]", waitTerminalOutput(t, tm, term.ID))
}

func TestTerminal_PassthroughHonoured(t *testing.T) {
	require.Equal(t, "key=[secret-value]", runEnvTerminal(t, envhygiene.Config{Passthrough: []string{"FOO_API_KEY"}}))
}

func TestTerminal_InheritAllHonoured(t *testing.T) {
	require.Equal(t, "key=[secret-value]", runEnvTerminal(t, envhygiene.Config{Inherit: "all"}))
}

func TestTerminal_ExplicitEnvStillApplied(t *testing.T) {
	tm := NewTerminalManager()
	term, err := tm.CreateTerminal("sh", []string{"-c", `printf 'v=[%s]' "$EXPLICIT"`}, "", map[string]string{"EXPLICIT": "yes"})
	require.NoError(t, err)
	require.Equal(t, "v=[yes]", waitTerminalOutput(t, tm, term.ID))
}

// terminal/create must filter by the session profile's env config.
func TestHandleTerminalCreate_UsesProfileEnvConfig(t *testing.T) {
	for _, tc := range []struct{ name, yaml, want string }{
		{"default", "id: test-profile\n", "key=[]"},
		{"passthrough", "id: test-profile\nenv:\n  passthrough: [FOO_API_KEY]\n", "key=[secret-value]"},
		{"inherit_all", "id: test-profile\nenv:\n  inherit: all\n", "key=[secret-value]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			t.Setenv("APS_DATA_PATH", dataDir)
			t.Setenv("FOO_API_KEY", "secret-value")
			dir := filepath.Join(dataDir, "profiles", "test-profile")
			require.NoError(t, os.MkdirAll(dir, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "profile.yaml"), []byte(tc.yaml), 0o644))

			server, _ := NewServer("test-profile", newMockAPSCore())
			sess := server.handleSessionNew(&JSONRPCRequest{JSONRPC: "2.0", Method: "session/new", ID: 1,
				Params: map[string]interface{}{"mode": "auto_approve"}})
			sessID := sess.Result.(SessionNewResult).SessionID

			resp := server.handleTerminalCreate(&JSONRPCRequest{JSONRPC: "2.0", Method: "terminal/create", ID: 2,
				Params: map[string]interface{}{
					"sessionId": sessID, "command": "sh",
					"arguments": []string{"-c", `printf 'key=[%s]' "$FOO_API_KEY"`},
				}})
			require.Nil(t, resp.Error)
			id := resp.Result.(TerminalCreateResult).TerminalID
			require.Equal(t, tc.want, waitTerminalOutput(t, server.terminalManager, id))
		})
	}
}
