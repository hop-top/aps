package voice_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"hop.top/aps/internal/core/envhygiene"
	"hop.top/aps/internal/voice"
)

// spawnEnvProbe starts a backend whose binary records FOO_API_KEY to a
// file, and returns what the spawned process saw.
func spawnEnvProbe(t *testing.T, envCfg envhygiene.Config) string {
	t.Helper()
	t.Setenv("FOO_API_KEY", "secret-value")
	dir := t.TempDir()
	out := filepath.Join(dir, "seen")
	bin := filepath.Join(dir, "backend.sh")
	script := "#!/bin/sh\nprintf 'key=[%s]' \"$FOO_API_KEY\" > \"$1\"\n"
	require.NoError(t, os.WriteFile(bin, []byte(script), 0o755))

	cfg := voice.GlobalBackendConfig{
		DefaultBackend: "moshi",
		Backends: map[string]voice.BackendBinConfig{
			"moshi": {Bin: bin, Args: []string{out}, Env: envCfg},
		},
	}
	m := voice.NewBackendManagerWithPIDPath(cfg, pidPath(t))
	require.NoError(t, m.Start(nil))
	t.Cleanup(func() { _ = m.Stop() })

	deadline := time.Now().Add(5 * time.Second)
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
	require.Equal(t, "key=[]", spawnEnvProbe(t, envhygiene.Config{}))
}

func TestBackendStart_PassthroughHonoured(t *testing.T) {
	require.Equal(t, "key=[secret-value]", spawnEnvProbe(t, envhygiene.Config{Passthrough: []string{"FOO_API_KEY"}}))
}

func TestBackendStart_InheritAllHonoured(t *testing.T) {
	require.Equal(t, "key=[secret-value]", spawnEnvProbe(t, envhygiene.Config{Inherit: "all"}))
}
