package acp

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"hop.top/aps/internal/core/envhygiene"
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
func helperArgs(out string, names ...string) []string {
	return append([]string{"-test.run=^TestHelperProcess$", "--", out}, names...)
}

func selfExe(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// runTerminalProbe runs the helper (this test binary) as a terminal and
// returns what it recorded for names.
func runTerminalProbe(t *testing.T, create func(tm *TerminalManager, args []string) (*Terminal, error), names ...string) string {
	t.Helper()
	tm := NewTerminalManager()
	out := filepath.Join(t.TempDir(), "seen")
	term, err := create(tm, helperArgs(out, names...))
	require.NoError(t, err)
	waitTerminalExit(t, tm, term.ID)
	b, err := os.ReadFile(out)
	require.NoError(t, err)
	return string(b)
}

func waitTerminalExit(t *testing.T, tm *TerminalManager, id string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		term, err := tm.GetTerminal(id)
		require.NoError(t, err)
		if term.State() == "exited" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("terminal did not exit")
}

func runEnvTerminal(t *testing.T, cfg envhygiene.Config) string {
	t.Helper()
	t.Setenv("FOO_API_KEY", "secret-value")
	return runTerminalProbe(t, func(tm *TerminalManager, args []string) (*Terminal, error) {
		return tm.CreateTerminalWithEnv(selfExe(t), args, "", nil, cfg)
	}, "FOO_API_KEY")
}

func TestTerminal_DropsCallerSecretByDefault(t *testing.T) {
	require.Equal(t, "FOO_API_KEY=[]", runEnvTerminal(t, envhygiene.Config{}))
}

func TestTerminal_CreateTerminalDefaultDropsSecret(t *testing.T) {
	t.Setenv("FOO_API_KEY", "secret-value")
	got := runTerminalProbe(t, func(tm *TerminalManager, args []string) (*Terminal, error) {
		return tm.CreateTerminal(selfExe(t), args, "", nil)
	}, "FOO_API_KEY")
	require.Equal(t, "FOO_API_KEY=[]", got)
}

func TestTerminal_PassthroughHonoured(t *testing.T) {
	require.Equal(t, "FOO_API_KEY=[secret-value]", runEnvTerminal(t, envhygiene.Config{Passthrough: []string{"FOO_API_KEY"}}))
}

func TestTerminal_InheritAllHonoured(t *testing.T) {
	require.Equal(t, "FOO_API_KEY=[secret-value]", runEnvTerminal(t, envhygiene.Config{Inherit: "all"}))
}

func TestTerminal_ExplicitEnvStillApplied(t *testing.T) {
	got := runTerminalProbe(t, func(tm *TerminalManager, args []string) (*Terminal, error) {
		return tm.CreateTerminal(selfExe(t), args, "", map[string]string{"EXPLICIT": "yes"})
	}, "EXPLICIT")
	require.Equal(t, "EXPLICIT=[yes]", got)
}

// terminal/create must filter by the session profile's env config.
func TestHandleTerminalCreate_UsesProfileEnvConfig(t *testing.T) {
	for _, tc := range []struct{ name, yaml, want string }{
		{"default", "id: test-profile\n", "FOO_API_KEY=[]"},
		{"passthrough", "id: test-profile\nenv:\n  passthrough: [FOO_API_KEY]\n", "FOO_API_KEY=[secret-value]"},
		{"inherit_all", "id: test-profile\nenv:\n  inherit: all\n", "FOO_API_KEY=[secret-value]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			t.Setenv("APS_DATA_PATH", dataDir)
			t.Setenv("FOO_API_KEY", "secret-value")
			dir := filepath.Join(dataDir, "profiles", "test-profile")
			require.NoError(t, os.MkdirAll(dir, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "profile.yaml"), []byte(tc.yaml), 0o644))

			server, _ := NewServer("test-profile", newMockAPSCore())
			sess := server.handleSessionNew(&JSONRPCRequest{
				JSONRPC: "2.0", Method: "session/new", ID: 1,
				Params: map[string]interface{}{"mode": "auto_approve"},
			})
			sessID := sess.Result.(SessionNewResult).SessionID

			out := filepath.Join(t.TempDir(), "seen")
			resp := server.handleTerminalCreate(&JSONRPCRequest{
				JSONRPC: "2.0", Method: "terminal/create", ID: 2,
				Params: map[string]interface{}{
					"sessionId": sessID, "command": selfExe(t),
					"arguments": helperArgs(out, "FOO_API_KEY"),
				},
			})
			require.Nil(t, resp.Error)
			waitTerminalExit(t, server.terminalManager, resp.Result.(TerminalCreateResult).TerminalID)
			b, err := os.ReadFile(out)
			require.NoError(t, err)
			require.Equal(t, tc.want, string(b))
		})
	}
}
