package styles

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestColorEnabled(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		args []string
		tty  bool
		want bool
	}{
		{"tty default", nil, nil, true, true},
		{"not a tty", nil, nil, false, false},
		{"NO_COLOR on tty", map[string]string{"NO_COLOR": "1"}, nil, true, false},
		{"NO_COLOR any non-empty value", map[string]string{"NO_COLOR": "yes"}, nil, true, false},
		{"NO_COLOR empty is unset", map[string]string{"NO_COLOR": ""}, nil, true, true},
		{"TERM dumb", map[string]string{"TERM": "dumb"}, nil, true, false},
		{"--no-color flag", nil, []string{"profile", "list", "--no-color"}, true, false},
		{"force beats non-tty", map[string]string{"CLICOLOR_FORCE": "1"}, nil, false, true},
		{"NO_COLOR beats force", map[string]string{"CLICOLOR_FORCE": "1", "NO_COLOR": "1"}, nil, false, false},
		{"force zero is off", map[string]string{"CLICOLOR_FORCE": "0"}, nil, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := colorEnabled(env(tc.env), tc.args, tc.tty); got != tc.want {
				t.Fatalf("colorEnabled = %v, want %v", got, tc.want)
			}
		})
	}
}

// Under `go test` stdout is not a terminal, so every exported style
// and badge must render plain text.
func TestRenderersPlainWhenStdoutNotTerminal(t *testing.T) {
	outs := map[string]string{
		"Title":  Title.Render("x"),
		"Bold":   Bold.Render("x"),
		"Dim":    Dim.Render("x"),
		"Error":  Error.Render("x"),
		"Kind":   KindBadge("builtin"),
		"Type":   TypeBadge("managed"),
		"Dot":    StatusDot(true),
		"Device": DeviceTypeBadge("mobile"),
		"State":  DeviceStateBadge("running"),
		"Dot2":   DeviceStateDot("failed"),
		"Health": HealthBadge("healthy"),
		"Policy": StrategyBadge("builtin"),
	}
	for name, out := range outs {
		if strings.Contains(out, "\x1b[") {
			t.Errorf("%s emitted escape sequence: %q", name, out)
		}
	}
}
