package core

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core/envhygiene"
)

func hygieneProfile(t *testing.T, cfg envhygiene.Config) *Profile {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("APS_DATA_PATH", tmp)
	t.Setenv("HOME", tmp)
	t.Setenv("XDG_CONFIG_HOME", tmp+"/xdg")
	t.Setenv("FOO_API_KEY", "leak")
	t.Setenv("KEEP_ME", "kept")
	p := &Profile{ID: "hyg", DisplayName: "Hyg", Env: cfg}
	require.NoError(t, SaveProfile(p))
	return p
}

func envMap(env []string) map[string]string {
	m := map[string]string{}
	for _, e := range env {
		if k, v, ok := strings.Cut(e, "="); ok {
			m[k] = v
		}
	}
	return m
}

func TestBuildEnvVars_DefaultDropsCallerKeys(t *testing.T) {
	p := hygieneProfile(t, envhygiene.Config{})
	env, err := buildEnvVars(p)
	require.NoError(t, err)
	m := envMap(env)
	assert.NotContains(t, m, "FOO_API_KEY")
	assert.NotContains(t, m, "KEEP_ME")
	assert.Contains(t, m, "HOME")
	assert.Contains(t, m, "PATH")
	assert.Equal(t, "hyg", m["APS_PROFILE_ID"])
}

func TestBuildEnvVars_PassthroughAndOverrides(t *testing.T) {
	p := hygieneProfile(t, envhygiene.Config{Passthrough: []string{"KEEP_ME"}})
	env, err := buildEnvVars(p)
	require.NoError(t, err)
	m := envMap(env)
	assert.Equal(t, "kept", m["KEEP_ME"])
	assert.NotContains(t, m, "FOO_API_KEY")

	keys, err := ResolveRunEnvKeys("hyg", []string{"EXTRA=1"})
	require.NoError(t, err)
	assert.Contains(t, keys, "EXTRA")
	assert.Contains(t, keys, "KEEP_ME")
	assert.NotContains(t, keys, "FOO_API_KEY")
}

func TestBuildEnvVars_SecretsStillArrive(t *testing.T) {
	p := hygieneProfile(t, envhygiene.Config{})
	dir, err := GetProfileDir(p.ID)
	require.NoError(t, err)
	require.NoError(t, writeFileForTest(dir+"/secrets.env", "SECRET_X=s3\n"))
	env, err := buildEnvVars(p)
	require.NoError(t, err)
	assert.Equal(t, "s3", envMap(env)["SECRET_X"])
}

func TestBuildEnvVars_InheritAllRestoresCallerEnv(t *testing.T) {
	p := hygieneProfile(t, envhygiene.Config{Inherit: "all"})
	env, err := buildEnvVars(p)
	require.NoError(t, err)
	m := envMap(env)
	assert.Equal(t, "leak", m["FOO_API_KEY"])
	assert.Equal(t, "kept", m["KEEP_ME"])
}

func writeFileForTest(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}

func TestBuildEnvVars_DefaultKeepsXDGProxyDropsSSHSock(t *testing.T) {
	p := hygieneProfile(t, envhygiene.Config{})
	t.Setenv("https_proxy", "http://proxy:3128")
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent.sock")
	env, err := buildEnvVars(p)
	require.NoError(t, err)
	m := envMap(env)
	assert.Contains(t, m, "XDG_CONFIG_HOME")
	assert.Equal(t, "http://proxy:3128", m["https_proxy"])
	assert.NotContains(t, m, "SSH_AUTH_SOCK")
}
