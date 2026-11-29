package adapter

import (
	"strings"
	"testing"
)

func hasKey(env []string, k string) bool {
	for _, e := range env {
		if strings.HasPrefix(e, k+"=") {
			return true
		}
	}
	return false
}

func TestAdapterBaseEnv(t *testing.T) {
	t.Setenv("FOO_API_KEY", "leak")
	t.Setenv("KEEP_ME", "k")

	if env := adapterBaseEnv(&Adapter{Config: map[string]any{}}); hasKey(env, "FOO_API_KEY") || hasKey(env, "KEEP_ME") || !hasKey(env, "PATH") {
		t.Fatalf("default allowlist wrong: %d entries", len(env))
	}
	env := adapterBaseEnv(&Adapter{Config: map[string]any{"env_passthrough": []any{"KEEP_ME"}}})
	if !hasKey(env, "KEEP_ME") || hasKey(env, "FOO_API_KEY") {
		t.Fatal("passthrough wrong")
	}
	env = adapterBaseEnv(&Adapter{Config: map[string]any{"env_inherit": "all"}})
	if !hasKey(env, "FOO_API_KEY") {
		t.Fatal("inherit all wrong")
	}
}
