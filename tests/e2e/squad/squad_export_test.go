package squad_e2e

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func profilesDir(home string) string {
	return filepath.Join(home, ".local", "share", "aps", "profiles")
}

func TestSquadExportImport_RoundTripTarGzAndYAML(t *testing.T) {
	t.Parallel()
	srcHome := t.TempDir()
	dstHomeTar := t.TempDir()
	dstHomeYAML := t.TempDir()
	outDir := t.TempDir()

	mustAPS(t, srcHome, "profile", "create", "alice", "--display-name", "Alice")
	mustAPS(t, srcHome, "profile", "create", "bob", "--display-name", "Bob")

	const secretSentinel = "E2E_SECRET_DO_NOT_LEAK_778899"
	aliceSecrets := filepath.Join(profilesDir(srcHome), "alice", "secrets.env")
	if err := os.WriteFile(aliceSecrets, []byte("OPENAI_API_KEY="+secretSentinel+"\n"), 0o600); err != nil {
		t.Fatalf("write alice secrets.env: %v", err)
	}

	mustAPS(t, srcHome, "squad", "create", "Alpha Team",
		"--type", "platform",
		"--domain", "core",
		"--description", "Core team",
		"--members", "alice,bob",
		"--golden-path-defined",
		"--scope-op", "read,write",
	)

	// Invalid --archive-format exits 2.
	_, _, err := runAPS(t, srcHome, "squad", "export", "alpha-team", "--archive-format", "zip")
	assertExitCode(t, err, 2, "export with invalid --archive-format")

	// Export tar.gz and verify JSON summary + no secret leak.
	tarPath := filepath.Join(outDir, "alpha-team.tar.gz")
	expOut := mustAPS(t, srcHome, "squad", "export", "alpha-team", "--out", tarPath, "--format", "json")
	var expSummary struct {
		SquadID       string   `json:"squad_id"`
		ArchiveFormat string   `json:"archive_format"`
		Path          string   `json:"path"`
		Bytes         int      `json:"bytes"`
		Profiles      []string `json:"profiles"`
	}
	mustJSON(t, expOut, &expSummary)
	if expSummary.SquadID != "alpha-team" || expSummary.ArchiveFormat != "tar.gz" || expSummary.Bytes == 0 || len(expSummary.Profiles) != 2 {
		t.Fatalf("export json summary mismatch: %+v", expSummary)
	}
	tarRaw, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatalf("read exported tarball: %v", err)
	}
	if bytes.Contains(tarRaw, []byte(secretSentinel)) {
		t.Fatal("exported tar.gz leaked secret value")
	}

	// Export YAML to file and via --out - to stdout.
	yamlPath := filepath.Join(outDir, "alpha-team.squad-bundle.yaml")
	mustAPS(t, srcHome, "squad", "export", "alpha-team", "--archive-format", "yaml", "--out", yamlPath)
	yamlRaw, err := os.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("read exported yaml: %v", err)
	}
	if bytes.Contains(yamlRaw, []byte(secretSentinel)) {
		t.Fatal("exported yaml leaked secret value")
	}
	stdoutYAML := mustAPS(t, srcHome, "squad", "export", "alpha-team", "--archive-format", "yaml", "--out", "-")
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(stdoutYAML), &doc); err != nil {
		t.Fatalf("stdout yaml invalid: %v\n%s", err, stdoutYAML)
	}
	if doc["squad"] == nil || doc["profiles"] == nil {
		t.Fatalf("stdout yaml missing squad/profiles: %v", doc)
	}

	// Dry-run import into dstHomeTar makes zero profile or squad writes.
	dryOut := mustAPS(t, dstHomeTar, "squad", "import", tarPath, "--dry-run", "--format", "json")
	var dryRes struct {
		DryRun      bool   `json:"dry_run"`
		SquadID     string `json:"squad_id"`
		SquadAction string `json:"squad_action"`
	}
	mustJSON(t, dryOut, &dryRes)
	if !dryRes.DryRun || dryRes.SquadID != "alpha-team" || dryRes.SquadAction != "create" {
		t.Fatalf("dry-run json mismatch: %+v", dryRes)
	}
	for _, p := range []string{
		filepath.Join(squadsDir(dstHomeTar), "alpha-team"),
		filepath.Join(profilesDir(dstHomeTar), "alice"),
		filepath.Join(profilesDir(dstHomeTar), "bob"),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("dry-run unexpectedly created %s (err=%v)", p, err)
		}
	}

	// Real tar.gz import creates squad + profiles without secrets.
	mustAPS(t, dstHomeTar, "squad", "import", tarPath, "--format", "json")
	var importedSquad struct {
		ID        string   `json:"id"`
		CreatedAt string   `json:"created_at"`
		Members   []string `json:"members"`
	}
	mustJSON(t, mustAPS(t, dstHomeTar, "squad", "show", "alpha-team", "--format", "json"), &importedSquad)
	if importedSquad.ID != "alpha-team" || strings.Join(importedSquad.Members, ",") != "alice,bob" {
		t.Fatalf("imported squad mismatch: %+v", importedSquad)
	}
	if _, stderr, err := runAPS(t, dstHomeTar, "squad", "check"); err != nil {
		t.Fatalf("squad check after tar.gz import failed: %v\nstderr: %s", err, stderr)
	}
	importedSecrets, err := os.ReadFile(filepath.Join(profilesDir(dstHomeTar), "alice", "secrets.env"))
	if err != nil {
		t.Fatalf("read imported secrets.env: %v", err)
	}
	if bytes.Contains(importedSecrets, []byte(secretSentinel)) {
		t.Fatal("imported secrets.env contained source secret")
	}

	// Re-import without --force fails; with --force succeeds and preserves created_at.
	if _, _, err := runAPS(t, dstHomeTar, "squad", "import", tarPath); err == nil {
		t.Fatal("expected duplicate import without --force to fail")
	}
	mustAPS(t, dstHomeTar, "squad", "import", tarPath, "--force")
	var afterForce struct {
		CreatedAt string `json:"created_at"`
	}
	mustJSON(t, mustAPS(t, dstHomeTar, "squad", "show", "alpha-team", "--format", "json"), &afterForce)
	if afterForce.CreatedAt != importedSquad.CreatedAt {
		t.Errorf("created_at changed after --force re-import: got %q, want %q", afterForce.CreatedAt, importedSquad.CreatedAt)
	}

	// YAML bundle import into dstHomeYAML succeeds cleanly.
	mustAPS(t, dstHomeYAML, "squad", "import", yamlPath)
	listOut := mustAPS(t, dstHomeYAML, "profile", "list", "--squad", "alpha-team")
	if !strings.Contains(listOut, "alice") || !strings.Contains(listOut, "bob") {
		t.Errorf("profile list --squad alpha-team missing members:\n%s", listOut)
	}
}

func TestSquadImport_DirectoryAndForceReimport(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	bundleDir := filepath.Join(t.TempDir(), "council")
	if err := os.MkdirAll(filepath.Join(bundleDir, "profiles"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeDir := func(desc string) {
		squadYAML := `id: council
name: Council
type: enabling
domain: advisory
description: ` + desc + `
members:
  - seat-a
  - seat-b
exit_condition:
  target_squad: core-team
  criteria: Advisory decision delivered
  deadline: 2026-12-31T00:00:00Z
`
		seatA := `version: v1
source_id: seat-a
profile:
  id: seat-a
  display_name: Seat A
  type: agent
`
		seatB := `version: v1
source_id: seat-b
profile:
  id: seat-b
  display_name: Seat B
  type: agent
`
		if err := os.WriteFile(filepath.Join(bundleDir, "squad.yaml"), []byte(squadYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundleDir, "profiles", "seat-a.aps-profile.yaml"), []byte(seatA), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundleDir, "profiles", "seat-b.aps-profile.yaml"), []byte(seatB), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeDir("Initial council")

	// Dry-run writes nothing.
	mustAPS(t, home, "squad", "import", bundleDir, "--dry-run")
	if _, err := os.Stat(filepath.Join(squadsDir(home), "council")); !os.IsNotExist(err) {
		t.Fatalf("dry-run wrote council dir: %v", err)
	}

	// Real import succeeds and passes squad check.
	mustAPS(t, home, "squad", "import", bundleDir)
	if _, stderr, err := runAPS(t, home, "squad", "check"); err != nil {
		t.Fatalf("squad check failed after directory import: %v\nstderr: %s", err, stderr)
	}

	var before struct {
		Description string `json:"description"`
		CreatedAt   string `json:"created_at"`
	}
	mustJSON(t, mustAPS(t, home, "squad", "show", "council", "--format", "json"), &before)
	if before.Description != "Initial council" {
		t.Fatalf("description = %q, want Initial council", before.Description)
	}

	// Re-import with --force updates description and preserves created_at.
	writeDir("Updated council")
	mustAPS(t, home, "squad", "import", bundleDir, "--force")
	var after struct {
		Description string `json:"description"`
		CreatedAt   string `json:"created_at"`
	}
	mustJSON(t, mustAPS(t, home, "squad", "show", "council", "--format", "json"), &after)
	if after.Description != "Updated council" {
		t.Errorf("description = %q, want Updated council", after.Description)
	}
	if after.CreatedAt != before.CreatedAt {
		t.Errorf("created_at changed: got %q, want %q", after.CreatedAt, before.CreatedAt)
	}
}

func TestSquadImport_InvalidIDRejectedBeforeForceDelete(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	mustAPS(t, home, "profile", "create", "alice", "--display-name", "Original Alice")

	badBundle := `squad:
  id: demo
  name: Demo
  type: platform
  domain: ops
  members:
    - alice
profiles:
  - id: alice
    display_name: Replaced Alice
  - id: ../escape
    display_name: Escape
`
	badPath := filepath.Join(t.TempDir(), "bad.squad-bundle.yaml")
	if err := os.WriteFile(badPath, []byte(badBundle), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := runAPS(t, home, "squad", "import", badPath, "--force"); err == nil {
		t.Fatal("expected invalid profile ID bundle to fail")
	}

	showAlice := mustAPS(t, home, "profile", "show", "alice", "--format", "json")
	if !strings.Contains(showAlice, "Original Alice") {
		t.Fatalf("existing alice profile was modified or deleted:\n%s", showAlice)
	}
}
