package a2a

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	a2a "github.com/a2aproject/a2a-go/a2a"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"

	a2apkg "hop.top/aps/internal/a2a"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
)

func runA2A(t *testing.T, profile string, args ...string) (string, string, error) {
	t.Helper()
	vp := viper.New()
	vp.Set("profile", profile)
	globals.SetViper(vp)
	t.Cleanup(func() { globals.SetViper(nil) })

	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("format", "", "")
	root.AddCommand(NewA2ACmd())
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"a2a"}, args...))
	err := root.Execute()
	return out.String(), errb.String(), err
}

func decodeA2A(t *testing.T, format, out string) map[string]any {
	t.Helper()
	var m map[string]any
	var err error
	if format == "json" {
		err = json.Unmarshal([]byte(out), &m)
	} else {
		err = yaml.Unmarshal([]byte(out), &m)
	}
	if err != nil {
		t.Fatalf("stdout is not one %s document: %v\n%q", format, err, out)
	}
	return m
}

func TestA2AToggleAndCardStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			t.Setenv("APS_DATA_PATH", t.TempDir())
			if err := core.CreateProfile("alice", core.Profile{DisplayName: "Alice"}); err != nil {
				t.Fatal(err)
			}

			out, _, err := runA2A(t, "alice", "toggle", "--enabled=on", "--port", "9001", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m := decodeA2A(t, format, out)
			if m["profile"] != "alice" || m["enabled"] != true || m["listen_addr"] != "127.0.0.1:9001" ||
				m["protocol_binding"] != "jsonrpc" || m["public_endpoint"] != "http://127.0.0.1:9001" {
				t.Errorf("toggle on doc = %v", m)
			}

			out, _, err = runA2A(t, "alice", "card", "show", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decodeA2A(t, format, out)
			if m["url"] == nil || m["preferredTransport"] == nil || m["name"] == nil {
				t.Errorf("card doc must keep json field names, got %v", m)
			}

			out, _, err = runA2A(t, "alice", "toggle", "--enabled=off", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m = decodeA2A(t, format, out)
			if m["enabled"] != false || m["profile"] != "alice" {
				t.Errorf("toggle off doc = %v", m)
			}
		})
	}
}

func TestA2AToggleHumanUnchanged(t *testing.T) {
	t.Setenv("APS_DATA_PATH", t.TempDir())
	if err := core.CreateProfile("alice", core.Profile{DisplayName: "Alice"}); err != nil {
		t.Fatal(err)
	}
	out, _, err := runA2A(t, "alice", "toggle", "--enabled=on")
	if err != nil {
		t.Fatal(err)
	}
	want := "A2A enabled for profile: alice\nProtocol binding: jsonrpc\nListen address: 127.0.0.1:8081\nPublic endpoint: http://127.0.0.1:8081\n"
	if out != want {
		t.Errorf("human toggle = %q, want %q", out, want)
	}
	out, _, _ = runA2A(t, "alice", "card", "show")
	if !strings.HasPrefix(out, "Agent Card for Profile: alice\nDisplay Name: Alice\n") {
		t.Errorf("human card = %q", out)
	}
}

func TestA2ATaskShowStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			t.Setenv("APS_DATA_PATH", t.TempDir())
			if err := core.CreateProfile("alice", core.Profile{DisplayName: "Alice"}); err != nil {
				t.Fatal(err)
			}
			if _, _, err := runA2A(t, "alice", "toggle", "--enabled=on"); err != nil {
				t.Fatal(err)
			}
			agents, err := core.GetAgentsDir()
			if err != nil {
				t.Fatal(err)
			}
			st, err := a2apkg.NewStorage(&a2apkg.StorageConfig{BasePath: filepath.Join(agents, "a2a", "alice")})
			if err != nil {
				t.Fatal(err)
			}
			task := &a2a.Task{
				ID:      a2a.TaskID("task-1"),
				Status:  a2a.TaskStatus{State: a2a.TaskStateWorking},
				History: []*a2a.Message{{ID: "m1", Role: a2a.MessageRoleUser, Parts: []a2a.Part{a2a.TextPart{Text: "hello"}}}},
			}
			if _, err := st.Save(context.Background(), task, nil, nil, 0); err != nil {
				t.Fatal(err)
			}

			out, _, err := runA2A(t, "alice", "tasks", "show", "task-1", "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			m := decodeA2A(t, format, out)
			if m["id"] != "task-1" {
				t.Errorf("task doc = %v", m)
			}
			if !strings.Contains(out, "hello") {
				t.Errorf("history text missing: %q", out)
			}

			out, _, _ = runA2A(t, "alice", "tasks", "show", "task-1")
			if !strings.HasPrefix(out, "Task ID: task-1\nStatus: working\n") {
				t.Errorf("human task show = %q", out)
			}
		})
	}
}

// cancel, subscribe and send reach a remote peer; their output paths are
// exercised directly.
func TestA2AWriteResultsStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			var buf bytes.Buffer
			if err := writeCancelResult(&buf, format, "t1", "worker"); err != nil {
				t.Fatal(err)
			}
			m := decodeA2A(t, format, buf.String())
			if m["task_id"] != "t1" || m["target"] != "worker" || m["cancelled"] != true {
				t.Errorf("cancel doc = %v", m)
			}

			buf.Reset()
			if err := writeSubscribeResult(&buf, format, "t1", "worker", "http://h/hook"); err != nil {
				t.Fatal(err)
			}
			m = decodeA2A(t, format, buf.String())
			if m["subscribed"] != true || m["webhook_url"] != "http://h/hook" || m["task_id"] != "t1" {
				t.Errorf("subscribe doc = %v", m)
			}

			buf.Reset()
			task := &a2a.Task{ID: "t9", Status: a2a.TaskStatus{State: a2a.TaskStateSubmitted}}
			if err := renderDoc(&buf, format, task, true); err != nil {
				t.Fatal(err)
			}
			if m = decodeA2A(t, format, buf.String()); m["id"] != "t9" {
				t.Errorf("task doc = %v", m)
			}
		})
	}

	var buf bytes.Buffer
	_ = writeCancelResult(&buf, "", "t1", "worker")
	_ = writeSubscribeResult(&buf, "", "t1", "worker", "http://h/hook")
	if want := "Task t1 cancelled successfully\nSubscribed to task t1\nWebhook URL: http://h/hook\n"; buf.String() != want {
		t.Errorf("human = %q, want %q", buf.String(), want)
	}
}
