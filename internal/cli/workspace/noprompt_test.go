package workspace

import (
	"errors"
	"strings"
	"testing"

	"hop.top/kit/go/console/output"
)

// Off a terminal every confirm-gated verb must fail with a usage error
// naming the flag or argument that answers the question, never with the
// prompt library's raw terminal error, and must change nothing.
func TestPromptingVerbsRefuseWithoutTerminal(t *testing.T) {
	cases := []struct {
		name    string
		args    func(id string) []string
		mention string
	}{
		{"role without role argument", func(id string) []string { return []string{"role", "bob", "--workspace", id} }, "role argument"},
		{"remove", func(id string) []string { return []string{"remove", "bob", id, "--profile", "alice"} }, "--force"},
		{"leave", func(id string) []string { return []string{"leave", "--workspace", id, "--profile", "bob"} }, "--force"},
		{"archive", func(id string) []string { return []string{"archive", id, "--profile", "alice"} }, "--force"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := seed(t)
			before := mustWS(t, "show", id, "--format", "json")

			out, _, err := runWS(t, tc.args(id)...)
			var oe *output.Error
			if !errors.As(err, &oe) {
				t.Fatalf("err = %v (%T), want *output.Error", err, err)
			}
			if oe.Code != output.CodeUsage || oe.ExitCode != 2 {
				t.Errorf("envelope = %s/%d, want USAGE/2", oe.Code, oe.ExitCode)
			}
			if !strings.Contains(oe.Message, tc.mention) || strings.Contains(oe.Message, "huh") {
				t.Errorf("message = %q, want it to name %q", oe.Message, tc.mention)
			}
			if out != "" {
				t.Errorf("stdout = %q, want empty", out)
			}
			if after := mustWS(t, "show", id, "--format", "json"); after != before {
				t.Errorf("workspace changed by a refused command\nbefore: %s\nafter:  %s", before, after)
			}
		})
	}
}
