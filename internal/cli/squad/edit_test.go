package squad

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	coresquad "hop.top/aps/internal/core/squad"
	"hop.top/kit/go/console/output"
)

func assertUsageExit2(t *testing.T, err error, context string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected usage error, got nil", context)
	}
	var outErr *output.Error
	if !errors.As(err, &outErr) {
		t.Fatalf("%s: expected *output.Error, got %T: %v", context, err, err)
	}
	if outErr.Code != output.CodeUsage || outErr.ExitCode != 2 {
		t.Errorf("%s: got code=%q exit=%d, want code=%q exit=2 (msg=%q)",
			context, outErr.Code, outErr.ExitCode, output.CodeUsage, outErr.Message)
	}
}

func TestCreate_ScopeAndExitConditionFlags(t *testing.T) {
	fresh := useDataDir(t)

	out := mustRun(t,
		"create", "Enable CI",
		"--type", "enabling",
		"--domain", "ci",
		"--members", "alice",
		"--scope-op", "read,write",
		"--scope-tool", "git,go",
		"--scope-network", "internal",
		"--scope-file", "*.go",
		"--scope-secret", "CI_TOKEN",
		"--exit-criteria", "CI migrated",
		"--exit-target", "app-team",
		"--exit-deadline", "2026-12-31",
		"--format", "json",
	)

	var rec map[string]any
	if err := json.Unmarshal([]byte(out), &rec); err != nil {
		t.Fatalf("create json: %v\n%s", err, out)
	}
	if rec["scope"] == nil || rec["exit_condition"] == nil {
		t.Fatalf("expected scope and exit_condition in JSON record: %v", rec)
	}

	fresh()
	s, err := defaultManager.Get("enable-ci")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if s.Scope == nil || strings.Join(s.Scope.Operations, ",") != "read,write" ||
		strings.Join(s.Scope.Tools, ",") != "git,go" ||
		strings.Join(s.Scope.Networks, ",") != "internal" ||
		strings.Join(s.Scope.FilePatterns, ",") != "*.go" ||
		strings.Join(s.Scope.Secrets, ",") != "CI_TOKEN" {
		t.Fatalf("persisted scope mismatch: %+v", s.Scope)
	}
	wantDeadline := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	if s.ExitCondition == nil || s.ExitCondition.SquadID != "enable-ci" ||
		s.ExitCondition.TargetSquad != "app-team" ||
		s.ExitCondition.Criteria != "CI migrated" ||
		!s.ExitCondition.Deadline.Equal(wantDeadline) {
		t.Fatalf("persisted exit condition mismatch: %+v", s.ExitCondition)
	}

	// RFC3339 deadline is also accepted.
	mustRun(t,
		"create", "RFC Squad",
		"--type", "enabling",
		"--domain", "ops",
		"--exit-criteria", "Handover complete",
		"--exit-target", "core-team",
		"--exit-deadline", "2026-06-15T14:30:00Z",
	)
	fresh()
	rfc, err := defaultManager.Get("rfc-squad")
	if err != nil {
		t.Fatalf("Get rfc-squad: %v", err)
	}
	wantRFC := time.Date(2026, 6, 15, 14, 30, 0, 0, time.UTC)
	if rfc.ExitCondition == nil || !rfc.ExitCondition.Deadline.Equal(wantRFC) {
		t.Fatalf("RFC3339 deadline mismatch: %+v", rfc.ExitCondition)
	}

	// Show text output renders scope and exit condition when present.
	showOut := mustRun(t, "show", "enable-ci")
	for _, want := range []string{"Scope:", "read,write", "git,go", "Exit:", "CI migrated", "app-team", "2026-12-31"} {
		if !strings.Contains(showOut, want) {
			t.Errorf("show text missing %q:\n%s", want, showOut)
		}
	}
}

func TestCreate_PartialExitFlagsReturnExit2(t *testing.T) {
	useDataDir(t)

	cases := []struct {
		name string
		args []string
	}{
		{
			name: "only criteria",
			args: []string{"create", "s1", "--type", "enabling", "--domain", "d", "--exit-criteria", "done"},
		},
		{
			name: "only target",
			args: []string{"create", "s2", "--type", "enabling", "--domain", "d", "--exit-target", "t"},
		},
		{
			name: "only deadline",
			args: []string{"create", "s3", "--type", "enabling", "--domain", "d", "--exit-deadline", "2026-12-31"},
		},
		{
			name: "missing deadline",
			args: []string{"create", "s4", "--type", "enabling", "--domain", "d", "--exit-criteria", "done", "--exit-target", "t"},
		},
		{
			name: "missing target",
			args: []string{"create", "s5", "--type", "enabling", "--domain", "d", "--exit-criteria", "done", "--exit-deadline", "2026-12-31"},
		},
		{
			name: "missing criteria",
			args: []string{"create", "s6", "--type", "enabling", "--domain", "d", "--exit-target", "t", "--exit-deadline", "2026-12-31"},
		},
		{
			name: "invalid deadline",
			args: []string{"create", "s7", "--type", "enabling", "--domain", "d", "--exit-criteria", "done", "--exit-target", "t", "--exit-deadline", "not-a-date"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runSquad(t, tc.args...)
			assertUsageExit2(t, err, tc.name)
		})
	}
}

func TestEdit_UpdatesFieldsAndPreservesCreatedAtAndMembers(t *testing.T) {
	fresh := useDataDir(t)

	mustRun(t,
		"create", "Ops Team",
		"--type", "platform",
		"--domain", "infra",
		"--description", "initial",
		"--members", "alice,bob",
		"--scope-op", "read",
	)
	orig, err := defaultManager.Get("ops-team")
	if err != nil {
		t.Fatalf("Get orig: %v", err)
	}

	out := mustRun(t,
		"edit", "ops-team",
		"--name", "Platform Ops",
		"--type", "enabling",
		"--domain", "platform-ops",
		"--description", "updated desc",
		"--golden-path",
		"--scope-tool", "git,kubectl",
		"--exit-criteria", "Self-service adopted",
		"--exit-target", "stream-a",
		"--exit-deadline", "2026-10-01",
		"--format", "json",
	)

	var rec map[string]any
	if err := json.Unmarshal([]byte(out), &rec); err != nil {
		t.Fatalf("edit json: %v\n%s", err, out)
	}
	if rec["name"] != "Platform Ops" || rec["type"] != "enabling" || rec["golden_path_defined"] != true {
		t.Errorf("edit json record mismatch: %v", rec)
	}

	fresh()
	got, err := defaultManager.Get("ops-team")
	if err != nil {
		t.Fatalf("Get after edit: %v", err)
	}
	if !got.CreatedAt.Equal(orig.CreatedAt) {
		t.Errorf("CreatedAt changed: got %v, want %v", got.CreatedAt, orig.CreatedAt)
	}
	if strings.Join(got.Members, ",") != "alice,bob" {
		t.Errorf("Members changed: got %v, want [alice bob]", got.Members)
	}
	if got.Name != "Platform Ops" || got.Type != coresquad.SquadTypeEnabling ||
		got.Domain != "platform-ops" || got.Description != "updated desc" ||
		!got.GoldenPathDefined {
		t.Errorf("edited metadata mismatch: %+v", got)
	}
	// --scope-tool replaced Tools while preserving unchanged Operations.
	if got.Scope == nil || strings.Join(got.Scope.Operations, ",") != "read" ||
		strings.Join(got.Scope.Tools, ",") != "git,kubectl" {
		t.Errorf("edited scope mismatch: %+v", got.Scope)
	}
	if got.ExitCondition == nil || got.ExitCondition.SquadID != "ops-team" ||
		got.ExitCondition.TargetSquad != "stream-a" ||
		got.ExitCondition.Criteria != "Self-service adopted" {
		t.Errorf("edited exit condition mismatch: %+v", got.ExitCondition)
	}

	// Replace --scope-op and confirm YAML output works.
	yOut := mustRun(t, "edit", "ops-team", "--scope-op", "write,exec", "--format", "yaml")
	var yRec map[string]any
	if err := yaml.Unmarshal([]byte(yOut), &yRec); err != nil {
		t.Fatalf("edit yaml: %v\n%s", err, yOut)
	}
	fresh()
	got2, err := defaultManager.Get("ops-team")
	if err != nil {
		t.Fatalf("Get after second edit: %v", err)
	}
	if strings.Join(got2.Scope.Operations, ",") != "write,exec" {
		t.Errorf("replaced scope-op = %v, want [write exec]", got2.Scope.Operations)
	}
}

func TestEdit_ZeroFlagsNoOpAndPartialExitReturnExit2(t *testing.T) {
	useDataDir(t)
	mustRun(t, "create", "Ops Team", "--type", "platform", "--domain", "infra", "--members", "alice")

	_, _, err := runSquad(t, "edit", "ops-team")
	assertUsageExit2(t, err, "edit with 0 flags")

	_, _, err = runSquad(t, "edit", "ops-team", "--note", "only audit note")
	assertUsageExit2(t, err, "edit with only --note")

	_, _, err = runSquad(t, "edit", "ops-team", "--exit-criteria", "partial only")
	assertUsageExit2(t, err, "edit with partial exit flags")

	_, _, err = runSquad(t, "edit", "ops-team", "--exit-criteria", "c", "--exit-target", "t", "--exit-deadline", "bad")
	assertUsageExit2(t, err, "edit with invalid exit deadline")
}

func TestCheck_PersistedExitConditionAndContracts(t *testing.T) {
	t.Run("enabling squad with cli exit condition passes", func(t *testing.T) {
		useDataDir(t)
		mustRun(t,
			"create", "Enable CI",
			"--type", "enabling",
			"--domain", "ci",
			"--members", "alice",
			"--exit-criteria", "CI adopted",
			"--exit-target", "stream-a",
			"--exit-deadline", "2026-12-31",
		)
		out, _, err := runSquad(t, "check", "--format", "json")
		if err != nil {
			t.Fatalf("check failed: %v\n%s", err, out)
		}
		var rows []checkRow
		if err := json.Unmarshal([]byte(out), &rows); err != nil {
			t.Fatalf("unmarshal check rows: %v\n%s", err, out)
		}
		found := false
		for _, r := range rows {
			if r.Check == "enabling-exit-defined" {
				found = true
				if r.Status != "PASS" {
					t.Errorf("enabling-exit-defined status = %s (%s), want PASS", r.Status, r.Detail)
				}
			}
		}
		if !found {
			t.Errorf("enabling-exit-defined row missing: %+v", rows)
		}
	})

	t.Run("enabling squad with empty exit_condition.squad_id is backfilled", func(t *testing.T) {
		useDataDir(t)
		dir, err := squadsDirForTest(t)
		if err != nil {
			t.Fatalf("squadsDirForTest: %v", err)
		}
		manifestDir := filepath.Join(dir, "legacy-enabler")
		if err := os.MkdirAll(manifestDir, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `id: legacy-enabler
name: Legacy Enabler
type: enabling
domain: migration
members:
  - alice
exit_condition:
  target_squad: app-team
  criteria: Migration finished
  deadline: 2026-12-31T00:00:00Z
`
		if err := os.WriteFile(filepath.Join(manifestDir, "manifest.yaml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}

		out, _, err := runSquad(t, "check", "--format", "json")
		if err != nil {
			t.Fatalf("check failed for backfilled squad_id: %v\n%s", err, out)
		}
	})

	t.Run("subsystem squad with persisted XaaS contract passes", func(t *testing.T) {
		useDataDir(t)
		dir, err := squadsDirForTest(t)
		if err != nil {
			t.Fatalf("squadsDirForTest: %v", err)
		}
		manifestDir := filepath.Join(dir, "ml-engine")
		if err := os.MkdirAll(manifestDir, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `id: ml-engine
name: ML Engine
type: complicated-subsystem
domain: ml
members:
  - alice
contracts:
  - id: ml-api-v1
    provider_squad: ml-engine
    consumer_squad: app-team
    mode: x-as-a-service
    version: 1.0.0
`
		if err := os.WriteFile(filepath.Join(manifestDir, "manifest.yaml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}

		out, _, err := runSquad(t, "check", "--format", "json")
		if err != nil {
			t.Fatalf("check failed for persisted contract: %v\n%s", err, out)
		}
	})
}
