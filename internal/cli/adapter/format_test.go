package adapter

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"

	"hop.top/aps/internal/cli/globals"
	coreadapter "hop.top/aps/internal/core/adapter"
	"hop.top/aps/internal/core/adapter/mobile"
)

// formatEnv isolates the data store and wires the global viper so the
// commands see the same --format / --profile / --workspace values the
// root command provides.
func formatEnv(t *testing.T, format string, extra map[string]any) {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("APS_DATA_PATH", tmp)
	t.Setenv("XDG_DATA_HOME", "")
	v := viper.New()
	v.Set("format", format)
	for k, val := range extra {
		v.Set(k, val)
	}
	globals.SetViper(v)
	t.Cleanup(func() { globals.SetViper(nil) })
}

// capture runs fn and returns what it wrote to stdout and stderr.
func capture(t *testing.T, fn func()) (stdout, stderr string) {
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

func runLeaf(t *testing.T, cmd *cobra.Command, args ...string) (string, string, error) {
	t.Helper()
	cmd.SetArgs(args)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	var err error
	out, errOut := capture(t, func() { err = cmd.Execute() })
	return out, errOut, err
}

// decodeDoc parses stdout as one document in the given format.
func decodeDoc(t *testing.T, format, out string) any {
	t.Helper()
	var got any
	var err error
	switch format {
	case "yaml":
		err = yaml.Unmarshal([]byte(out), &got)
	default:
		err = json.Unmarshal([]byte(out), &got)
	}
	if err != nil {
		t.Fatalf("stdout is not a single %s document: %v\n%q", format, err, out)
	}
	return got
}

func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("document is %T, want object", v)
	}
	return m
}

type formatMode struct {
	name   string // test label
	format string // --format value ("" = unset)
	decode string // how stdout must parse
	flags  []string
}

var formatModes = []formatMode{
	{name: "format-json", format: "json", decode: "json"},
	{name: "format-yaml", format: "yaml", decode: "yaml"},
	{name: "legacy-json-flag", format: "", decode: "json", flags: []string{"--json"}},
	{name: "format-wins-over-json-flag", format: "yaml", decode: "yaml", flags: []string{"--json"}},
}

func seedAdapter(t *testing.T, name, typ string) {
	t.Helper()
	if _, err := defaultManager.CreateAdapter(name, coreadapter.AdapterType(typ),
		coreadapter.DefaultStrategyForType(coreadapter.AdapterType(typ)),
		coreadapter.ScopeGlobal, ""); err != nil {
		t.Fatalf("seed adapter: %v", err)
	}
}

func seedMobile(t *testing.T, id, profile string, status mobile.PairingState) {
	t.Helper()
	reg, err := getRegistry()
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	defer reg.Close()
	now := time.Now()
	if err := reg.RegisterAdapter(&mobile.MobileAdapter{
		AdapterID: id, ProfileID: profile, AdapterName: "Pixel", AdapterOS: "android",
		RegisteredAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour),
		Status: status,
	}); err != nil {
		t.Fatalf("seed mobile: %v", err)
	}
}

func TestFormatCreate(t *testing.T) {
	for _, m := range formatModes {
		t.Run(m.name, func(t *testing.T) {
			formatEnv(t, m.format, nil)
			args := append([]string{"fmt-create", "--type", "messenger"}, m.flags...)
			out, _, err := runLeaf(t, newCreateCmd(), args...)
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			doc := asMap(t, decodeDoc(t, m.decode, out))
			if doc["name"] != "fmt-create" || doc["type"] != "messenger" {
				t.Errorf("doc = %v", doc)
			}
			for _, k := range []string{"scope", "strategy", "path", "created_at"} {
				if _, ok := doc[k]; !ok {
					t.Errorf("missing key %q in %v", k, doc)
				}
			}
		})
	}
}

func TestFormatStatus(t *testing.T) {
	for _, m := range formatModes {
		t.Run(m.name, func(t *testing.T) {
			formatEnv(t, m.format, nil)
			seedAdapter(t, "fmt-status", "messenger")
			out, _, err := runLeaf(t, newStatusCmd(), append([]string{"fmt-status"}, m.flags...)...)
			if err != nil {
				t.Fatalf("status: %v", err)
			}
			doc := asMap(t, decodeDoc(t, m.decode, out))
			if doc["name"] != "fmt-status" || doc["state"] != "stopped" {
				t.Errorf("doc = %v", doc)
			}
		})
	}
}

func TestFormatStatusHumanUnchanged(t *testing.T) {
	for _, f := range []string{"", "table"} {
		formatEnv(t, f, nil)
		seedAdapter(t, "fmt-human", "messenger")
		out, _, err := runLeaf(t, newStatusCmd(), "fmt-human")
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if !strings.Contains(out, "Device: fmt-human") || !strings.Contains(out, "State:") {
			t.Errorf("format %q: human view changed: %q", f, out)
		}
		if strings.HasPrefix(strings.TrimSpace(out), "{") {
			t.Errorf("format %q: human view rendered json", f)
		}
	}
}

func TestFormatLinkAddAndDelete(t *testing.T) {
	for _, m := range formatModes {
		t.Run(m.name, func(t *testing.T) {
			formatEnv(t, m.format, nil)
			seedAdapter(t, "fmt-link", "protocol")

			out, _, err := runLeaf(t, newLinkAddCmd(), append([]string{"fmt-link"}, m.flags...)...)
			if err == nil {
				t.Fatal("link add without --profile should still fail")
			}
			_ = out

			formatEnv(t, m.format, map[string]any{"profile": "noor"})
			seedAdapter(t, "fmt-link", "protocol")
			out, _, err = runLeaf(t, newLinkAddCmd(), append([]string{"fmt-link"}, m.flags...)...)
			if err != nil {
				t.Fatalf("link add: %v", err)
			}
			doc := asMap(t, decodeDoc(t, m.decode, out))
			if doc["device"] != "fmt-link" || doc["profile"] != "noor" || doc["linked"] != true {
				t.Errorf("link add doc = %v", doc)
			}

			out, _, err = runLeaf(t, newLinkDeleteCmd(), append([]string{"fmt-link"}, m.flags...)...)
			if err != nil {
				t.Fatalf("link delete: %v", err)
			}
			doc = asMap(t, decodeDoc(t, m.decode, out))
			if doc["device"] != "fmt-link" || doc["linked"] != false {
				t.Errorf("link delete doc = %v", doc)
			}
		})
	}
}

func TestFormatLinkDryRunIsOneDocument(t *testing.T) {
	formatEnv(t, "json", map[string]any{"profile": "noor", "kit.dry_run": true})
	seedAdapter(t, "fmt-dry", "protocol")
	out, _, err := runLeaf(t, newLinkAddCmd(), "fmt-dry")
	if err != nil {
		t.Fatalf("link add --dry-run: %v", err)
	}
	doc := asMap(t, decodeDoc(t, "json", out))
	if doc["dry_run"] != true || doc["linked"] != false {
		t.Errorf("doc = %v", doc)
	}
}

func TestFormatApproveRejectRevokePending(t *testing.T) {
	for _, m := range formatModes {
		t.Run(m.name, func(t *testing.T) {
			formatEnv(t, m.format, map[string]any{"profile": "noor"})
			seedMobile(t, "dev-a", "noor", mobile.PairingStatePending)
			seedMobile(t, "dev-b", "noor", mobile.PairingStatePending)

			out, _, err := runLeaf(t, newPendingCmd(), m.flags...)
			if err != nil {
				t.Fatalf("pending: %v", err)
			}
			rows, ok := decodeDoc(t, m.decode, out).([]any)
			if !ok || len(rows) != 2 {
				t.Fatalf("pending doc = %v", out)
			}
			if asMap(t, rows[0])["device_id"] == nil {
				t.Errorf("pending row = %v", rows[0])
			}

			out, _, err = runLeaf(t, newApproveCmd(), append([]string{"dev-a"}, m.flags...)...)
			if err != nil {
				t.Fatalf("approve: %v", err)
			}
			doc := asMap(t, decodeDoc(t, m.decode, out))
			if doc["device_id"] != "dev-a" || doc["status"] != "approved" {
				t.Errorf("approve doc = %v", doc)
			}

			out, _, err = runLeaf(t, newRejectCmd(), append([]string{"dev-b"}, m.flags...)...)
			if err != nil {
				t.Fatalf("reject: %v", err)
			}
			doc = asMap(t, decodeDoc(t, m.decode, out))
			if doc["device_id"] != "dev-b" || doc["status"] != "rejected" {
				t.Errorf("reject doc = %v", doc)
			}

			out, _, err = runLeaf(t, newRevokeCmd(), append([]string{"dev-a", "--force"}, m.flags...)...)
			if err != nil {
				t.Fatalf("revoke: %v", err)
			}
			doc = asMap(t, decodeDoc(t, m.decode, out))
			if doc["device_id"] != "dev-a" || doc["status"] != "revoked" || doc["revoked"] != true {
				t.Errorf("revoke doc = %v", doc)
			}

			// no pending device left: structured output is still a document.
			out, _, err = runLeaf(t, newPendingCmd(), m.flags...)
			if err != nil {
				t.Fatalf("pending (empty): %v", err)
			}
			empty, ok := decodeDoc(t, m.decode, out).([]any)
			if !ok || len(empty) != 0 {
				t.Errorf("empty pending = %q, want []", out)
			}
		})
	}
}

func TestFormatApproveAllEmptyAndRevokeAllEmpty(t *testing.T) {
	formatEnv(t, "json", map[string]any{"profile": "noor"})
	out, _, err := runLeaf(t, newApproveCmd(), "--all")
	if err != nil {
		t.Fatalf("approve --all: %v", err)
	}
	doc := asMap(t, decodeDoc(t, "json", out))
	if doc["approved"] != float64(0) || doc["profile"] != "noor" {
		t.Errorf("approve --all doc = %v", doc)
	}
	out, _, err = runLeaf(t, newRevokeCmd(), "--all", "--force")
	if err != nil {
		t.Fatalf("revoke --all: %v", err)
	}
	doc = asMap(t, decodeDoc(t, "json", out))
	if doc["revoked"] != float64(0) {
		t.Errorf("revoke --all doc = %v", doc)
	}
}

func TestFormatApproveHumanUnchanged(t *testing.T) {
	formatEnv(t, "table", map[string]any{"profile": "noor"})
	seedMobile(t, "dev-h", "noor", mobile.PairingStatePending)
	out, _, err := runLeaf(t, newApproveCmd(), "dev-h")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if !strings.Contains(out, "Device 'dev-h' approved.") {
		t.Errorf("human line changed: %q", out)
	}
}

func TestFormatAttachAndPresence(t *testing.T) {
	for _, m := range formatModes {
		t.Run(m.name, func(t *testing.T) {
			formatEnv(t, m.format, map[string]any{"workspace": "ws-1"})
			out, _, err := runLeaf(t, newAttachCmd(), append([]string{"dev-1", "--role", "viewer"}, m.flags...)...)
			if err != nil {
				t.Fatalf("attach: %v", err)
			}
			doc := asMap(t, decodeDoc(t, m.decode, out))
			if len(doc) == 0 {
				t.Errorf("attach doc empty: %q", out)
			}

			out, _, err = runLeaf(t, newPresenceCmd(), m.flags...)
			if err != nil {
				t.Fatalf("presence: %v", err)
			}
			rows, ok := decodeDoc(t, m.decode, out).([]any)
			if !ok || len(rows) != 1 || asMap(t, rows[0])["device_id"] != "dev-1" {
				t.Errorf("presence = %q, want one dev-1 row", out)
			}

			out, _, err = runLeaf(t, newPresenceCmd(), append([]string{"ws-empty"}, m.flags...)...)
			if err != nil {
				t.Fatalf("presence (empty): %v", err)
			}
			empty, ok := decodeDoc(t, m.decode, out).([]any)
			if !ok || len(empty) != 0 {
				t.Errorf("presence with no devices = %q, want []", out)
			}
		})
	}
}

func TestFormatChannelsEmpty(t *testing.T) {
	for _, m := range formatModes {
		t.Run(m.name, func(t *testing.T) {
			formatEnv(t, m.format, nil)
			seedAdapter(t, "fmt-chan", "messenger")
			out, _, err := runLeaf(t, newChannelsCmd(), append([]string{"fmt-chan"}, m.flags...)...)
			if err != nil {
				t.Fatalf("channels: %v", err)
			}
			doc := asMap(t, decodeDoc(t, m.decode, out))
			ch, ok := doc["channels"].([]any)
			if !ok || len(ch) != 0 || doc["messenger"] != "fmt-chan" || doc["count"] != float64(0) && doc["count"] != 0 {
				t.Errorf("channels doc = %v", doc)
			}
		})
	}
}

// Output-path coverage for verbs that start, stop or send: only the
// document builders run, never the verbs themselves.
func TestFormatRuntimeDocuments(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			formatEnv(t, format, nil)
			started := time.Now()
			cases := map[string]func() error{
				"start": func() error {
					return renderStartJSON("m1", &coreadapter.AdapterRuntime{State: coreadapter.StateRunning, PID: 7, StartedAt: &started})
				},
				"stop": func() error { return renderStopJSON("m1") },
				"test": func() error {
					return renderTestJSON("m1", "noor", []testStep{{Number: 1, Name: "Normalize", Status: "ok"}})
				},
			}
			for name, fn := range cases {
				var err error
				out, _ := capture(t, func() { err = fn() })
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				doc := asMap(t, decodeDoc(t, format, out))
				switch name {
				case "start":
					if doc["name"] != "m1" || doc["state"] != "running" {
						t.Errorf("start doc = %v", doc)
					}
				case "stop":
					if doc["state"] != "stopped" {
						t.Errorf("stop doc = %v", doc)
					}
				case "test":
					if doc["healthy"] != true || doc["messenger"] != "m1" {
						t.Errorf("test doc = %v", doc)
					}
				}
			}
		})
	}
}

func TestStructuredFormatResolution(t *testing.T) {
	cases := []struct {
		format string
		legacy bool
		want   string
	}{
		{"", false, ""},
		{"table", false, ""},
		{"table", true, "json"},
		{"", true, "json"},
		{"json", false, "json"},
		{"yaml", false, "yaml"},
		{"YAML", true, "yaml"},
	}
	for _, c := range cases {
		formatEnv(t, c.format, nil)
		if got := structuredFormat(c.legacy); got != c.want {
			t.Errorf("format=%q legacy=%v: got %q want %q", c.format, c.legacy, got, c.want)
		}
	}
}

// The messenger mirrors share constructors with the adapter commands.
func TestFormatMessengerMirror(t *testing.T) {
	formatEnv(t, "json", nil)
	seedAdapter(t, "fmt-mirror", "messenger")
	out, _, err := runLeaf(t, NewMessengerCmd(), "status", "fmt-mirror")
	if err != nil {
		t.Fatalf("messenger status: %v", err)
	}
	doc := asMap(t, decodeDoc(t, "json", out))
	if doc["name"] != "fmt-mirror" {
		t.Errorf("doc = %v", doc)
	}
}
