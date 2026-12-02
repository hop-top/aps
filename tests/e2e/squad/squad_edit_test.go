package squad_e2e

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func assertExitCode(t *testing.T, err error, want int, ctx string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected exit %d, got nil", ctx, want)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("%s: expected *exec.ExitError, got %T: %v", ctx, err, err)
	}
	if exitErr.ExitCode() != want {
		t.Errorf("%s: exit code = %d, want %d", ctx, exitErr.ExitCode(), want)
	}
}

func TestSquadEdit_LifecycleScopeExitConditionAndExitCodes(t *testing.T) {
	t.Parallel()
	home := t.TempDir()

	// Partial --exit-* on create exits 2.
	_, _, err := runAPS(t, home, "squad", "create", "Bad Enabler",
		"--type", "enabling", "--domain", "ci", "--exit-criteria", "only criteria")
	assertExitCode(t, err, 2, "create with partial --exit-*")

	// Create enabling squad with scope and exit condition.
	mustAPS(t, home, "squad", "create", "Enable CI",
		"--type", "enabling",
		"--domain", "ci",
		"--members", "alice,bob",
		"--scope-op", "read,write",
		"--scope-tool", "git",
		"--exit-criteria", "CI adopted",
		"--exit-target", "app-team",
		"--exit-deadline", "2026-12-31",
	)

	// Show text output includes scope and exit condition.
	showOut := mustAPS(t, home, "squad", "show", "enable-ci")
	for _, want := range []string{"Scope:", "read,write", "git", "Exit:", "CI adopted", "app-team", "2026-12-31"} {
		if !strings.Contains(showOut, want) {
			t.Errorf("show missing %q:\n%s", want, showOut)
		}
	}

	// aps squad check passes enabling-exit-defined across process boundary.
	if _, stderr, err := runAPS(t, home, "squad", "check"); err != nil {
		t.Fatalf("squad check on enabling squad with exit condition failed: %v\nstderr: %s", err, stderr)
	}

	// Capture created_at before edit.
	var before struct {
		CreatedAt string   `json:"created_at"`
		Members   []string `json:"members"`
	}
	mustJSON(t, mustAPS(t, home, "squad", "show", "enable-ci", "--format", "json"), &before)

	// 0-flag edit exits 2.
	_, _, err = runAPS(t, home, "squad", "edit", "enable-ci")
	assertExitCode(t, err, 2, "edit with 0 flags")

	// Partial --exit-* on edit exits 2.
	_, _, err = runAPS(t, home, "squad", "edit", "enable-ci", "--exit-criteria", "partial")
	assertExitCode(t, err, 2, "edit with partial --exit-*")

	// Valid edit updates fields and preserves created_at and members.
	editOut := mustAPS(t, home, "squad", "edit", "enable-ci",
		"--description", "Migration team",
		"--scope-tool", "git,go",
		"--format", "json",
	)
	var after struct {
		Description string   `json:"description"`
		CreatedAt   string   `json:"created_at"`
		Members     []string `json:"members"`
		Scope       struct {
			Operations []string `json:"operations"`
			Tools      []string `json:"tools"`
		} `json:"scope"`
	}
	mustJSON(t, editOut, &after)
	if after.Description != "Migration team" {
		t.Errorf("description = %q, want Migration team", after.Description)
	}
	if after.CreatedAt != before.CreatedAt {
		t.Errorf("created_at changed: got %q, want %q", after.CreatedAt, before.CreatedAt)
	}
	if strings.Join(after.Members, ",") != "alice,bob" {
		t.Errorf("members = %v, want [alice bob]", after.Members)
	}
	if strings.Join(after.Scope.Operations, ",") != "read,write" ||
		strings.Join(after.Scope.Tools, ",") != "git,go" {
		t.Errorf("scope = %+v", after.Scope)
	}
}
