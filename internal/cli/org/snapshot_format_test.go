package org

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"hop.top/aps/internal/core"
)

// runSnapshotCmd executes `org snapshot args...` under a root that
// declares the global --format flag and returns what reached stdout.
func runSnapshotCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "aps", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().String("format", "", "")
	root.PersistentFlags().String("output", "", "")
	root.AddCommand(NewOrgCmd())
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{"org", "snapshot"}, args...))

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	runErr := root.Execute()
	os.Stdout = orig
	_ = w.Close()
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatal(err)
	}
	return buf.String(), runErr
}

func seedOrg(t *testing.T) {
	t.Helper()
	t.Setenv("APS_DATA_PATH", t.TempDir())
	if err := core.CreateProfile("boss", core.Profile{DisplayName: "Boss"}); err != nil {
		t.Fatal(err)
	}
	if err := core.CreateProfile("dev", core.Profile{DisplayName: "Dev", ReportsTo: "boss"}); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotGlobalFormatStructured(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			seedOrg(t)
			out, err := runSnapshotCmd(t, "--format", format)
			if err != nil {
				t.Fatal(err)
			}
			var doc snapshotDoc
			if format == "json" {
				err = json.Unmarshal([]byte(out), &doc)
			} else {
				err = yaml.Unmarshal([]byte(out), &doc)
			}
			if err != nil {
				t.Fatalf("stdout is not one %s document: %v\n%q", format, err, out)
			}
			if len(doc.Nodes) != 2 || len(doc.Edges) != 1 || doc.Edges[0].Manager != "boss" || doc.Scope.Type != scopeAll {
				t.Errorf("doc = %+v", doc)
			}
		})
	}
}

func TestSnapshotFormatFlagsAgreeOrConflict(t *testing.T) {
	seedOrg(t)
	out, err := runSnapshotCmd(t, "--format", "json", "--snapshot-format", "json")
	if err != nil || !json.Valid([]byte(out)) {
		t.Fatalf("matching flags: err=%v out=%q", err, out)
	}
	out, err = runSnapshotCmd(t, "--format", "json", "--snapshot-format", "mermaid")
	if err == nil || !strings.Contains(err.Error(), "conflicts") || out != "" {
		t.Fatalf("conflicting flags: err=%v out=%q", err, out)
	}
}

func TestSnapshotLocalFormatUnchanged(t *testing.T) {
	seedOrg(t)
	out, err := runSnapshotCmd(t)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "Boss (boss)\n  Dev (dev)\n") {
		t.Errorf("default tree = %q", out)
	}
	out, err = runSnapshotCmd(t, "--snapshot-format", "yaml")
	if err != nil || !strings.Contains(out, "captured_at:") {
		t.Fatalf("local yaml: err=%v out=%q", err, out)
	}
}
