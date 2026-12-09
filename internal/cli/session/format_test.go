package session

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"

	"hop.top/aps/internal/cli/globals"
	coresession "hop.top/aps/internal/core/session"
	"hop.top/kit/go/console/progress"
)

func formatGlobals(t *testing.T, format string) {
	t.Helper()
	t.Setenv("APS_DATA_PATH", t.TempDir())
	v := viper.New()
	v.Set("format", format)
	globals.SetViper(v)
	t.Cleanup(func() { globals.SetViper(nil) })
}

func captureStd(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	ro, wo, _ := os.Pipe()
	re, we, _ := os.Pipe()
	os.Stdout, os.Stderr = wo, we
	done := make(chan [2]string)
	go func() {
		var a, b bytes.Buffer
		c := make(chan struct{})
		go func() { _, _ = io.Copy(&b, re); close(c) }()
		_, _ = io.Copy(&a, ro)
		<-c
		done <- [2]string{a.String(), b.String()}
	}()
	fn()
	_ = wo.Close()
	_ = we.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	r := <-done
	return r[0], r[1]
}

func decodeSessionDoc(t *testing.T, format, out string) map[string]any {
	t.Helper()
	var got map[string]any
	var err error
	if format == "yaml" {
		err = yaml.Unmarshal([]byte(out), &got)
	} else {
		err = json.Unmarshal([]byte(out), &got)
	}
	if err != nil {
		t.Fatalf("stdout is not one %s document: %v\n%q", format, err, out)
	}
	return got
}

func registerSession(t *testing.T, id string) *coresession.SessionInfo {
	t.Helper()
	sess := &coresession.SessionInfo{
		ID: id, ProfileID: "noor", Command: "echo", Status: coresession.SessionActive,
		Tier: coresession.TierBasic, CreatedAt: time.Now(), LastSeenAt: time.Now(),
		Environment: map[string]string{"OPENAI_API_KEY": "sk-abcdefghijklmnopqrstuvwxyz0123456789", "EDITOR": "vim"},
	}
	if err := coresession.GetRegistry().Register(sess); err != nil {
		t.Fatalf("Register: %v", err)
	}
	return sess
}

func TestSessionInspectFormats(t *testing.T) {
	cases := []struct {
		name, format string
		args         []string
		decode       string
	}{
		{"format-json", "json", nil, "json"},
		{"format-yaml", "yaml", nil, "yaml"},
		{"legacy-json", "", []string{"--json"}, "json"},
		{"legacy-json-pretty", "", []string{"--json", "--pretty"}, "json"},
		{"format-wins-over-json", "yaml", []string{"--json"}, "yaml"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			formatGlobals(t, c.format)
			registerSession(t, "fmt-inspect-"+c.name)
			cmd := NewInspectCmd()
			cmd.SetArgs(append([]string{"fmt-inspect-" + c.name}, c.args...))
			var err error
			out, _ := captureStd(t, func() { err = cmd.Execute() })
			if err != nil {
				t.Fatalf("inspect: %v", err)
			}
			doc := decodeSessionDoc(t, c.decode, out)
			if doc["id"] != "fmt-inspect-"+c.name || doc["profile_id"] != "noor" || doc["status"] != "active" {
				t.Errorf("doc = %v", doc)
			}
			if strings.Contains(out, "sk-abcdefghijklmnopqrstuvwxyz0123456789") {
				t.Errorf("token leaked: %q", out)
			}
		})
	}
}

func TestSessionInspectLegacyJSONUnchanged(t *testing.T) {
	formatGlobals(t, "")
	sess := registerSession(t, "fmt-inspect-compact")
	cmd := NewInspectCmd()
	cmd.SetArgs([]string{sess.ID, "--json"})
	out, _ := captureStd(t, func() { _ = cmd.Execute() })
	if strings.Contains(out, "\n  ") || !strings.HasPrefix(out, `{"id":"fmt-inspect-compact"`) {
		t.Errorf("legacy --json must stay compact, got %q", out)
	}
}

func TestSessionInspectHumanUnchanged(t *testing.T) {
	formatGlobals(t, "table")
	sess := registerSession(t, "fmt-inspect-human")
	cmd := NewInspectCmd()
	cmd.SetArgs([]string{sess.ID})
	out, _ := captureStd(t, func() { _ = cmd.Execute() })
	if !strings.Contains(out, "PROPERTY") || !strings.Contains(out, "fmt-inspect-human") {
		t.Errorf("human view changed: %q", out)
	}
}

func TestSessionDeleteTerminateFormats(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			formatGlobals(t, format)
			// Sessions without a tmux socket or PID: no process or tmux
			// server is touched.
			term := registerSession(t, "fmt-term-"+format)
			term.PID, term.TmuxSocket = 0, ""
			ctx := progress.WithReporter(t.Context(), progress.JSONL(io.Discard))
			var err error
			out, errOut := captureStd(t, func() { err = terminateSession(ctx, term, false, 1) })
			if err != nil {
				t.Fatalf("terminate: %v", err)
			}
			doc := decodeSessionDoc(t, format, out)
			if doc["id"] != term.ID || doc["terminated"] != true || doc["status"] != "inactive" {
				t.Errorf("terminate doc = %v", doc)
			}
			if !strings.Contains(errOut, "Terminating session") {
				t.Errorf("progress line should move to stderr, got %q", errOut)
			}

			del := registerSession(t, "fmt-del-"+format)
			out, _ = captureStd(t, func() { err = deleteSession(t.Context(), del) })
			if err != nil {
				t.Fatalf("delete: %v", err)
			}
			doc = decodeSessionDoc(t, format, out)
			if doc["id"] != del.ID || doc["deleted"] != true {
				t.Errorf("delete doc = %v", doc)
			}
		})
	}
}

func TestSessionDeleteTerminateHumanUnchanged(t *testing.T) {
	formatGlobals(t, "table")
	term := registerSession(t, "fmt-term-human")
	ctx := progress.WithReporter(t.Context(), progress.JSONL(io.Discard))
	out, _ := captureStd(t, func() { _ = terminateSession(ctx, term, false, 1) })
	if out != "Terminating session fmt-term-human...\nSession fmt-term-human terminated\n" {
		t.Errorf("terminate human output changed: %q", out)
	}
	del := registerSession(t, "fmt-del-human")
	out, _ = captureStd(t, func() { _ = deleteSession(t.Context(), del) })
	if out != "Session fmt-del-human deleted\n" {
		t.Errorf("delete human output changed: %q", out)
	}
}

func TestSessionDetachFormats(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			formatGlobals(t, format)
			// No registered session carries a tmux socket, so detachAll
			// detaches nothing and never runs tmux.
			var err error
			out, _ := captureStd(t, func() { err = detachAll(coresession.GetRegistry()) })
			if err != nil {
				t.Skipf("detach --all needs tmux on PATH: %v", err)
			}
			doc := decodeSessionDoc(t, format, out)
			if doc["detached"] != false || doc["count"] != 0 && doc["count"] != float64(0) {
				t.Errorf("detach doc = %v", doc)
			}
			if s, ok := doc["sessions"].([]any); !ok || len(s) != 0 {
				t.Errorf("sessions = %v, want []", doc["sessions"])
			}

			var buf bytes.Buffer
			if err := renderDoc(&buf, format, newDetachDoc([]string{"s1"})); err != nil {
				t.Fatal(err)
			}
			one := decodeSessionDoc(t, format, buf.String())
			if one["id"] != "s1" || one["detached"] != true {
				t.Errorf("single detach doc = %v", one)
			}
		})
	}
}

func TestSessionDetachHumanUnchanged(t *testing.T) {
	formatGlobals(t, "")
	var err error
	out, _ := captureStd(t, func() { err = detachAll(coresession.GetRegistry()) })
	if err != nil {
		t.Skipf("detach --all needs tmux on PATH: %v", err)
	}
	if out != "No active sessions\n" && out != "Detached from 0 session(s)\n" {
		t.Errorf("human detach output changed: %q", out)
	}
}
