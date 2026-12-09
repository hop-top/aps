package cli

import (
	"bytes"
	"encoding/json"
	"testing"

	"gopkg.in/yaml.v3"
)

func decodeMisc(t *testing.T, format, out string) map[string]any {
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

func TestMiscWritersStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			var buf bytes.Buffer
			a := &actionDoc{ID: "deploy", Title: "Deploy", Type: "sh", Path: "/p/deploy.sh", AcceptsStdin: true}
			if err := writeActionShow(&buf, format, a); err != nil {
				t.Fatal(err)
			}
			m := decodeMisc(t, format, buf.String())
			if m["id"] != "deploy" || m["type"] != "sh" || m["path"] != "/p/deploy.sh" || m["accepts_stdin"] != true {
				t.Errorf("action show doc = %v", m)
			}

			buf.Reset()
			if err := writeActionPreview(&buf, format, "alice", "deploy", "/p/deploy.sh"); err != nil {
				t.Fatal(err)
			}
			m = decodeMisc(t, format, buf.String())
			if m["profile"] != "alice" || m["action"] != "deploy" || m["dry_run"] != true {
				t.Errorf("action preview doc = %v", m)
			}

			buf.Reset()
			if err := writeDocsResult(&buf, format, "/data/docs"); err != nil {
				t.Fatal(err)
			}
			if m = decodeMisc(t, format, buf.String()); m["path"] != "/data/docs" {
				t.Errorf("docs doc = %v", m)
			}

			buf.Reset()
			if err := writeVoiceService(&buf, format, true, "running"); err != nil {
				t.Fatal(err)
			}
			if m = decodeMisc(t, format, buf.String()); m["state"] != "running" || m["running"] != true {
				t.Errorf("voice doc = %v", m)
			}
			buf.Reset()
			_ = writeVoiceService(&buf, format, false, "stopped")
			if m = decodeMisc(t, format, buf.String()); m["state"] != "stopped" || m["running"] != false {
				t.Errorf("voice stopped doc = %v", m)
			}
		})
	}
}

func TestMiscWritersHumanUnchanged(t *testing.T) {
	var buf bytes.Buffer
	_ = writeActionShow(&buf, "", &actionDoc{ID: "deploy", Title: "Deploy", Type: "sh", Path: "/p", AcceptsStdin: true})
	_ = writeActionPreview(&buf, "", "alice", "deploy", "/p")
	_ = writeDocsResult(&buf, "", "/d")
	_ = writeVoiceService(&buf, "", true, "Voice backend started.")
	_ = writeVoiceService(&buf, "", false, "stopped")
	want := "ID: deploy\nTitle: Deploy\nType: sh\nPath: /p\nAccepts Stdin: true\n" +
		"Would run action 'deploy' from profile 'alice'\nPath: /p\n" +
		"Documentation generated at: /d\n" +
		"Voice backend started.\nstopped\n"
	if buf.String() != want {
		t.Errorf("human = %q, want %q", buf.String(), want)
	}
}
