package cli

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/ai/toolspec"
)

func runSpecJSON(t *testing.T) map[string]any {
	t.Helper()
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetArgs([]string{"spec", "--format", "json"})
	t.Cleanup(func() { rootCmd.SetOut(nil); rootCmd.SetArgs(nil) })
	require.NoError(t, rootCmd.Execute())
	var got map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &got), out.String())
	return got
}

func TestSpec_SchemaVersionIsKitLatest(t *testing.T) {
	got := runSpecJSON(t)
	assert.Equal(t, toolspec.LatestSchemaVersion, got["schema_version"])
	assert.Equal(t, "aps", got["tool"])
}

func TestSpec_CarriesCuratedKnowledge(t *testing.T) {
	got := runSpecJSON(t)
	assert.Len(t, got["error_patterns"], len(apsErrorPatterns()))
	assert.Len(t, got["workflows"], len(apsWorkflows()))
	require.Contains(t, got, "state_introspection")
	assert.NotEmpty(t, got["commands"])
}

func TestSpec_RegisteredAndNoHandRolledToolspec(t *testing.T) {
	var hasSpec, hasToolspec bool
	for _, c := range rootCmd.Commands() {
		switch c.Name() {
		case "spec":
			hasSpec = true
		case "toolspec":
			hasToolspec = true
		}
	}
	assert.True(t, hasSpec, "spec command not registered")
	assert.False(t, hasToolspec, "hand-rolled toolspec command must not be served")
}
