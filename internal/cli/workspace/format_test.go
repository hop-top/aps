package workspace

// Every converted workspace command must honour the global --format
// flag (json, yaml) and keep the legacy local --json flag working as an
// alias of --format json. Tests run each command through a throwaway
// root with the persistent globals the real root declares, against an
// isolated data dir.

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"hop.top/aps/internal/cli/prompt"
	"hop.top/aps/internal/core/multidevice"
)

// isolate points every store at a temp dir and forces non-TTY stdin.
func isolate(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", filepath.Join(tmp, "home"))
	t.Setenv("APS_DATA_PATH", filepath.Join(tmp, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "cfg"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "xdata"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "cache"))
	t.Setenv("APS_PROFILE", "")
	prev := prompt.StdinIsTerminal
	prompt.StdinIsTerminal = func() bool { return false }
	t.Cleanup(func() { prompt.StdinIsTerminal = prev })
	return tmp
}

// runWS executes `workspace <args>` under a root carrying the persistent
// globals, returning captured stdout and stderr.
func runWS(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("format", "", "")
	root.PersistentFlags().String("profile", "", "")
	root.PersistentFlags().String("workspace", "", "")
	root.PersistentFlags().Bool("dry-run", false, "")
	root.AddCommand(NewWorkspaceCmd())
	var errb bytes.Buffer
	root.SetErr(&errb)
	root.SetArgs(append([]string{"workspace"}, args...))

	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	runErr := root.Execute()
	_ = w.Close()
	os.Stdout = old
	return <-done, errb.String(), runErr
}

func mustWS(t *testing.T, args ...string) string {
	t.Helper()
	out, errs, err := runWS(t, args...)
	if err != nil {
		t.Fatalf("workspace %v: %v\nstdout: %s\nstderr: %s", args, err, out, errs)
	}
	return out
}

// seed creates workspace "demo" owned by alice with bob joined and
// returns its canonical ID.
func seed(t *testing.T) string {
	t.Helper()
	isolate(t)
	out := mustWS(t, "create", "demo", "--profile", "alice", "--json")
	var ws struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out), &ws); err != nil || ws.ID == "" {
		t.Fatalf("seed create: %v\n%s", err, out)
	}
	mustWS(t, "join", ws.ID, "--profile", "bob")
	return ws.ID
}

func parse(t *testing.T, mode, out string) any {
	t.Helper()
	var v any
	var err error
	switch mode {
	case "yaml":
		err = yaml.Unmarshal([]byte(out), &v)
	default:
		err = json.Unmarshal([]byte(out), &v)
	}
	if err != nil {
		t.Fatalf("%s stdout does not parse: %v\n%s", mode, err, out)
	}
	return v
}

func obj(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("want object, got %T: %v", v, v)
	}
	return m
}

func arr(t *testing.T, v any) []any {
	t.Helper()
	a, ok := v.([]any)
	if !ok {
		t.Fatalf("want array, got %T: %v", v, v)
	}
	return a
}

func hasKeys(t *testing.T, m map[string]any, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			t.Errorf("missing key %q in %v", k, m)
		}
	}
}

// modes: how each run selects structured output. legacy marks the local
// --json flag; the others use the global --format.
var modes = []struct {
	name   string
	flags  []string
	legacy bool
}{
	{"json", []string{"--format", "json"}, false},
	{"yaml", []string{"--format", "yaml"}, false},
	{"legacy", []string{"--json"}, true},
}

type readCase struct {
	name string
	// args builds the command; id is the seeded workspace ID.
	args func(id string) []string
	// prep runs extra setup and may return a per-run args rewriter data.
	prep  func(t *testing.T, id string)
	check func(t *testing.T, doc any)
}

func TestFormat_Reads(t *testing.T) {
	cases := []readCase{
		{
			name: "show",
			args: func(id string) []string { return []string{"show", id} },
			check: func(t *testing.T, doc any) {
				m := obj(t, doc)
				hasKeys(t, m, "id", "config", "state", "agents")
			},
		},
		{
			name: "members",
			args: func(id string) []string { return []string{"members", id} },
			check: func(t *testing.T, doc any) {
				a := arr(t, doc)
				if len(a) != 2 {
					t.Fatalf("members: want 2, got %d", len(a))
				}
				hasKeys(t, obj(t, a[0]), "profile_id", "role", "status")
			},
		},
		{
			name: "tasks-empty",
			args: func(id string) []string { return []string{"tasks", id} },
			check: func(t *testing.T, doc any) {
				if a := arr(t, doc); len(a) != 0 {
					t.Fatalf("want empty array, got %v", a)
				}
			},
		},
		{
			name: "audit",
			args: func(id string) []string { return []string{"audit", id} },
			check: func(t *testing.T, doc any) {
				a := arr(t, doc)
				if len(a) == 0 {
					t.Fatal("audit: want events from create/join")
				}
			},
		},
		{
			name: "caps-empty",
			args: func(id string) []string { return []string{"caps", "--workspace", id} },
			check: func(t *testing.T, doc any) {
				if a := arr(t, doc); len(a) != 0 {
					t.Fatalf("want empty array, got %v", a)
				}
			},
		},
		{
			name: "agents-empty",
			args: func(id string) []string { return []string{"agents", "--workspace", id, "--cap", "x"} },
			check: func(t *testing.T, doc any) {
				if a := arr(t, doc); len(a) != 0 {
					t.Fatalf("want empty array, got %v", a)
				}
			},
		},
		{
			name: "ctx-get",
			args: func(id string) []string { return []string{"ctx", "get", "k", "--workspace", id} },
			prep: func(t *testing.T, id string) {
				mustWS(t, "ctx", "set", "k", "v1", "--workspace", id, "--profile", "alice")
			},
			check: func(t *testing.T, doc any) {
				m := obj(t, doc)
				hasKeys(t, m, "key", "value", "version")
				if m["value"] != "v1" {
					t.Errorf("value = %v", m["value"])
				}
			},
		},
		{
			name: "ctx-history",
			args: func(id string) []string { return []string{"ctx", "history", "k", "--workspace", id} },
			prep: func(t *testing.T, id string) {
				mustWS(t, "ctx", "set", "k", "v1", "--workspace", id, "--profile", "alice")
				mustWS(t, "ctx", "set", "k", "v2", "--workspace", id, "--profile", "alice")
			},
			check: func(t *testing.T, doc any) {
				// Mutation history is not persisted across invocations,
				// so a fresh process sees an empty log: still an array.
				arr(t, doc)
			},
		},
		{
			name: "ctx-history-empty",
			args: func(id string) []string { return []string{"ctx", "history", "nope", "--workspace", id} },
			check: func(t *testing.T, doc any) {
				if a := arr(t, doc); len(a) != 0 {
					t.Fatalf("want empty array, got %v", a)
				}
			},
		},
		{
			name: "activity",
			args: func(id string) []string { return []string{"activity", id} },
			prep: func(t *testing.T, id string) {
				pub := multidevice.NewManager().GetPublisher(id)
				if err := pub.PublishProfileUpdate(id, "alice", map[string]interface{}{"name": "x"}); err != nil {
					t.Fatal(err)
				}
			},
			check: func(t *testing.T, doc any) {
				a := arr(t, doc)
				if len(a) != 1 {
					t.Fatalf("activity: want 1 event, got %d", len(a))
				}
				hasKeys(t, obj(t, a[0]), "id", "workspace_id", "event_type", "timestamp")
			},
		},
		{
			name: "activity-empty",
			args: func(id string) []string { return []string{"activity", id} },
			check: func(t *testing.T, doc any) {
				if a := arr(t, doc); len(a) != 0 {
					t.Fatalf("want empty array, got %v", a)
				}
			},
		},
		{
			name: "conflicts-show",
			args: func(id string) []string { return []string{"conflicts", "show", "c1", "--workspace", id} },
			prep: func(t *testing.T, id string) { seedConflict(t, id, "c1") },
			check: func(t *testing.T, doc any) {
				m := obj(t, doc)
				hasKeys(t, m, "id", "workspace_id", "type", "status", "resource", "events")
				if len(arr(t, m["events"])) != 2 {
					t.Errorf("events: %v", m["events"])
				}
			},
		},
	}

	for _, tc := range cases {
		for _, m := range modes {
			t.Run(tc.name+"/"+m.name, func(t *testing.T) {
				id := seed(t)
				if tc.prep != nil {
					tc.prep(t, id)
				}
				args := append(tc.args(id), m.flags...)
				out, errs, err := runWS(t, args...)
				if err != nil {
					t.Fatalf("%v: %v\nstderr: %s", args, err, errs)
				}
				tc.check(t, parse(t, m.name, out))
			})
		}
	}
}

// The legacy flag is an exact alias: same bytes as --format json.
func TestFormat_LegacyJSONEqualsFormatJSON(t *testing.T) {
	id := seed(t)
	mustWS(t, "ctx", "set", "k", "v1", "--workspace", id, "--profile", "alice")
	for _, args := range [][]string{
		{"show", id},
		{"members", id},
		{"tasks", id},
		{"audit", id},
		{"caps", "--workspace", id},
		{"ctx", "get", "k", "--workspace", id},
		{"ctx", "history", "k", "--workspace", id},
	} {
		a := mustWS(t, append(append([]string{}, args...), "--json")...)
		b := mustWS(t, append(append([]string{}, args...), "--format", "json")...)
		if a != b {
			t.Errorf("%v: --json differs from --format json\n%s\nvs\n%s", args, a, b)
		}
	}
}

// --format wins over --json when both are given.
func TestFormat_FormatWinsOverLegacyJSON(t *testing.T) {
	id := seed(t)
	out := mustWS(t, "show", id, "--json", "--format", "yaml")
	if strings.HasPrefix(strings.TrimSpace(out), "{") {
		t.Fatalf("--format yaml must win over --json, got JSON:\n%s", out)
	}
	m := obj(t, parse(t, "yaml", out))
	hasKeys(t, m, "id", "state")

	// --format table (human) also wins over --json.
	out = mustWS(t, "show", id, "--json", "--format", "table")
	if !strings.Contains(out, "Name:     demo") {
		t.Fatalf("--format table must win over --json:\n%s", out)
	}
}

type writeCase struct {
	name   string
	args   func(id string) []string
	prep   func(t *testing.T, id string)
	legacy bool // has the legacy --json flag
	check  func(t *testing.T, id string, doc any)
}

func TestFormat_Writes(t *testing.T) {
	cases := []writeCase{
		{
			name:   "create",
			legacy: true,
			args:   func(string) []string { return []string{"create", "second", "--profile", "alice"} },
			check: func(t *testing.T, _ string, doc any) {
				m := obj(t, doc)
				hasKeys(t, m, "id", "config", "state")
			},
		},
		{
			name:   "join",
			legacy: true,
			args:   func(id string) []string { return []string{"join", id, "--profile", "carol"} },
			check: func(t *testing.T, _ string, doc any) {
				m := obj(t, doc)
				hasKeys(t, m, "profile_id", "role")
				if m["profile_id"] != "carol" {
					t.Errorf("profile_id = %v", m["profile_id"])
				}
			},
		},
		{
			name:   "role",
			legacy: true,
			args: func(id string) []string {
				return []string{"role", "bob", "observer", "--workspace", id}
			},
			check: func(t *testing.T, id string, doc any) {
				m := obj(t, doc)
				if m["agent"] != "bob" || m["role"] != "observer" || m["workspace"] != id {
					t.Errorf("role doc: %v", m)
				}
			},
		},
		{
			name:   "leave",
			legacy: true,
			args: func(id string) []string {
				return []string{"leave", "--workspace", id, "--profile", "bob", "--force"}
			},
			check: func(t *testing.T, id string, doc any) {
				m := obj(t, doc)
				if m["status"] != "left" || m["profile"] != "bob" || m["workspace"] != id {
					t.Errorf("leave doc: %v", m)
				}
			},
		},
		{
			name:   "remove",
			legacy: true,
			args: func(id string) []string {
				return []string{"remove", "bob", id, "--profile", "alice", "--force"}
			},
			check: func(t *testing.T, _ string, doc any) {
				m := obj(t, doc)
				if m["status"] != "removed" || m["agent"] != "bob" || m["actor"] != "alice" {
					t.Errorf("remove doc: %v", m)
				}
			},
		},
		{
			name:   "archive",
			legacy: true,
			args:   func(id string) []string { return []string{"archive", id, "--force"} },
			check: func(t *testing.T, id string, doc any) {
				m := obj(t, doc)
				if m["status"] != "archived" || m["workspace"] != id {
					t.Errorf("archive doc: %v", m)
				}
			},
		},
		{
			name: "use",
			args: func(id string) []string { return []string{"use", id} },
			check: func(t *testing.T, id string, doc any) {
				m := obj(t, doc)
				if m["workspace"] != id || m["active"] != true {
					t.Errorf("use doc: %v", m)
				}
				hasKeys(t, m, "agents_online")
			},
		},
		{
			name:   "send",
			legacy: true,
			args: func(id string) []string {
				return []string{"send", "bob", "--workspace", id, "--profile", "alice", "--action", "ping"}
			},
			check: func(t *testing.T, _ string, doc any) {
				m := obj(t, doc)
				hasKeys(t, m, "id", "sender_id", "recipient_id", "action", "status")
			},
		},
		{
			name:   "sync",
			legacy: true,
			args:   func(id string) []string { return []string{"sync", id, "--device", "dev-1"} },
			check: func(t *testing.T, _ string, doc any) {
				m := obj(t, doc)
				hasKeys(t, m, "workspace_id", "device_id", "events_processed",
					"duration_ms", "conflicts_detected", "auto_resolved", "manual_pending")
			},
		},
		{
			name:   "ctx-set",
			legacy: true,
			args: func(id string) []string {
				return []string{"ctx", "set", "k", "v1", "--workspace", id, "--profile", "alice"}
			},
			check: func(t *testing.T, _ string, doc any) {
				m := obj(t, doc)
				hasKeys(t, m, "key", "value", "version")
			},
		},
		{
			name:   "ctx-delete",
			legacy: true,
			prep: func(t *testing.T, id string) {
				mustWS(t, "ctx", "set", "k", "v1", "--workspace", id, "--profile", "alice")
			},
			args: func(id string) []string {
				return []string{"ctx", "delete", "k", "--workspace", id, "--profile", "alice", "--force"}
			},
			check: func(t *testing.T, _ string, doc any) {
				m := obj(t, doc)
				if m["key"] != "k" || m["status"] != "deleted" {
					t.Errorf("ctx delete doc: %v", m)
				}
			},
		},
		{
			name:   "conflicts-resolve",
			legacy: true,
			prep:   func(t *testing.T, id string) { seedConflict(t, id, "c1") },
			args: func(id string) []string {
				return []string{"conflicts", "resolve", "c1", "--workspace", id, "--force"}
			},
			check: func(t *testing.T, id string, doc any) {
				m := obj(t, doc)
				if m["conflict_id"] != "c1" || m["status"] != "resolved" ||
					m["strategy"] != "lww" || m["workspace_id"] != id {
					t.Errorf("resolve doc: %v", m)
				}
			},
		},
	}

	for _, tc := range cases {
		for _, m := range modes {
			if m.legacy && !tc.legacy {
				continue
			}
			t.Run(tc.name+"/"+m.name, func(t *testing.T) {
				id := seed(t)
				if tc.prep != nil {
					tc.prep(t, id)
				}
				args := append(tc.args(id), m.flags...)
				out, errs, err := runWS(t, args...)
				if err != nil {
					t.Fatalf("%v: %v\nstderr: %s", args, err, errs)
				}
				tc.check(t, id, parse(t, m.name, out))
			})
		}
	}
}

// A structured run keeps stdout to the single document: prose preview
// and notes from conflicts resolve go to stderr.
func TestFormat_ResolveStdoutIsOnlyTheDocument(t *testing.T) {
	id := seed(t)
	seedConflict(t, id, "c1")
	out, errs, err := runWS(t, "conflicts", "resolve", "c1", "--workspace", id,
		"--force", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("stdout is not one document: %v\n%s", err, out)
	}
	if !strings.Contains(errs, "Conflict:") {
		t.Errorf("preview should land on stderr, got %q", errs)
	}
}

// Human output stays byte-identical when no structured format is asked.
func TestFormat_HumanOutputUnchanged(t *testing.T) {
	id := seed(t)

	out := mustWS(t, "create", "third", "--profile", "alice")
	want := "Created workspace 'third'\n\n  Next steps:\n" +
		"    aps workspace join third\n    aps workspace use third\n"
	if out != want {
		t.Errorf("create human output changed:\n%q\nwant\n%q", out, want)
	}

	out = mustWS(t, "show", id)
	for _, s := range []string{"Name:     demo\n", "State:    active\n", "Owner:    alice\n", "Agents:   2\n"} {
		if !strings.Contains(out, s) {
			t.Errorf("show human output lost %q:\n%s", s, out)
		}
	}

	out = mustWS(t, "tasks", id)
	if !strings.Contains(out, "No tasks in this workspace.") {
		t.Errorf("tasks empty human output changed: %q", out)
	}

	out = mustWS(t, "join", id, "--profile", "carol")
	if !strings.HasPrefix(out, "Joined '"+id+"' as contributor\n") {
		t.Errorf("join human output changed: %q", out)
	}

	out = mustWS(t, "role", "bob", "observer", "--workspace", id)
	if out != "Set role of 'bob' to 'observer' in workspace '"+id+"'\n" {
		t.Errorf("role human output changed: %q", out)
	}

	out = mustWS(t, "ctx", "set", "k", "v1", "--workspace", id, "--profile", "alice")
	if out != "Set 'k' = 'v1' (v1)\n" {
		t.Errorf("ctx set human output changed: %q", out)
	}
	out = mustWS(t, "ctx", "get", "k", "--workspace", id)
	if out != "v1\n" {
		t.Errorf("ctx get human output changed: %q", out)
	}

	out = mustWS(t, "caps", "--workspace", id)
	if out != "No capabilities registered.\n" {
		t.Errorf("caps human output changed: %q", out)
	}
}

func seedConflict(t *testing.T, wsID, conflictID string) {
	t.Helper()
	now := time.Now().UTC()
	c := &multidevice.Conflict{
		ID:          conflictID,
		WorkspaceID: wsID,
		Type:        multidevice.ConflictConcurrentWrite,
		Status:      multidevice.ConflictPending,
		Resource:    "profile/alice",
		DetectedAt:  now,
		Events: []*multidevice.WorkspaceEvent{
			{
				ID: "e1", WorkspaceID: wsID, DeviceID: "dev-1", Timestamp: now.Add(-time.Minute),
				EventType: multidevice.EventProfileUpdated, Version: 1,
			},
			{
				ID: "e2", WorkspaceID: wsID, DeviceID: "dev-2", Timestamp: now,
				EventType: multidevice.EventProfileUpdated, Version: 2,
			},
		},
	}
	if err := multidevice.NewConflictStore(wsID).Save(c); err != nil {
		t.Fatal(err)
	}
}
