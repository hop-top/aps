package directory

import (
	"bytes"
	"encoding/json"
	"testing"

	"gopkg.in/yaml.v3"

	"hop.top/aps/internal/agntcy/discovery"
)

// Every directory verb reaches a remote service; the output paths are
// exercised directly with canned results.

func decodeAny(t *testing.T, format, out string) any {
	t.Helper()
	var v any
	var err error
	if format == "json" {
		err = json.Unmarshal([]byte(out), &v)
	} else {
		err = yaml.Unmarshal([]byte(out), &v)
	}
	if err != nil {
		t.Fatalf("stdout is not one %s document: %v\n%q", format, err, out)
	}
	return v
}

func TestDirectoryResultsStructured(t *testing.T) {
	record := map[string]any{"name": "alice", "version": "1"}
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			var buf bytes.Buffer
			if err := writeDeleteResult(&buf, format, "alice"); err != nil {
				t.Fatal(err)
			}
			m := decodeAny(t, format, buf.String()).(map[string]any)
			if m["profile"] != "alice" || m["deleted"] != true {
				t.Errorf("delete doc = %v", m)
			}

			buf.Reset()
			if err := writeRegisterResult(&buf, format, "alice", record); err != nil {
				t.Fatal(err)
			}
			m = decodeAny(t, format, buf.String()).(map[string]any)
			if rec, _ := m["record"].(map[string]any); m["registered"] != true || rec["name"] != "alice" {
				t.Errorf("register doc = %v", m)
			}

			buf.Reset()
			if err := writeShowRecord(&buf, format, record); err != nil {
				t.Fatal(err)
			}
			m = decodeAny(t, format, buf.String()).(map[string]any)
			if m["name"] != "alice" || m["version"] != "1" {
				t.Errorf("show doc = %v", m)
			}

			buf.Reset()
			if err := writeDiscoverResults(&buf, format, nil); err != nil {
				t.Fatal(err)
			}
			if l, ok := decodeAny(t, format, buf.String()).([]any); !ok || len(l) != 0 {
				t.Errorf("empty discover = %q, want []", buf.String())
			}

			buf.Reset()
			err := writeDiscoverResults(&buf, format, []discovery.DiscoveryResult{
				{Name: "bob", Endpoint: "http://b", Capabilities: []string{"a2a"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			l := decodeAny(t, format, buf.String()).([]any)
			if len(l) != 1 || l[0].(map[string]any)["name"] != "bob" {
				t.Errorf("discover doc = %v", l)
			}
		})
	}
}

func TestDirectoryHumanUnchanged(t *testing.T) {
	var buf bytes.Buffer
	_ = writeDeleteResult(&buf, "", "alice")
	_ = writeDiscoverResults(&buf, "", nil)
	_ = writeDiscoverResults(&buf, "", []discovery.DiscoveryResult{{Name: "bob", Endpoint: "http://b", Capabilities: []string{"a2a"}}})
	want := "Deleted profile alice from AGNTCY Directory\nNo agents found matching the query.\nFound 1 agent(s):\n\n  Name: bob\n  URL:  http://b\n  Caps: [a2a]\n\n"
	if buf.String() != want {
		t.Errorf("human = %q, want %q", buf.String(), want)
	}
	buf.Reset()
	_ = writeShowRecord(&buf, "", map[string]any{"a": "b"})
	if want := "{\n  \"a\": \"b\"\n}\n"; buf.String() != want {
		t.Errorf("human show = %q", buf.String())
	}
}
