package voice_test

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
	"hop.top/aps/internal/voice"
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
func helperArgs(out string) []string {
	return []string{"-test.run=^TestHelperProcess$", "--", out, "FOO_API_KEY"}
}

func selfExe(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// spawnEnvProbe starts a backend whose binary is this test binary
// re-exec'd as the helper, and returns the FOO_API_KEY the spawned
// process saw.
func spawnEnvProbe(t *testing.T, envCfg envhygiene.Config) string {
	t.Helper()
	t.Setenv("FOO_API_KEY", "secret-value")
	out := filepath.Join(t.TempDir(), "seen")
	cfg := voice.GlobalBackendConfig{
		DefaultBackend: "moshi",
		Backends: map[string]voice.BackendBinConfig{
			"moshi": {Bin: selfExe(t), Args: helperArgs(out), Env: envCfg},
		},
	}
	m := voice.NewBackendManagerWithPIDPath(cfg, pidPath(t))
	require.NoError(t, m.Start(nil))
	t.Cleanup(func() { _ = m.Stop() })

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(out); err == nil && len(b) > 0 {
			return string(b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("backend did not record its env")
	return ""
}

func TestBackendStart_DropsCallerSecretByDefault(t *testing.T) {
	require.Equal(t, "FOO_API_KEY=[]", spawnEnvProbe(t, envhygiene.Config{}))
}

func TestBackendStart_PassthroughHonoured(t *testing.T) {
	require.Equal(t, "FOO_API_KEY=[secret-value]", spawnEnvProbe(t, envhygiene.Config{Passthrough: []string{"FOO_API_KEY"}}))
}

func TestBackendStart_InheritAllHonoured(t *testing.T) {
	require.Equal(t, "FOO_API_KEY=[secret-value]", spawnEnvProbe(t, envhygiene.Config{Inherit: "all"}))
}
