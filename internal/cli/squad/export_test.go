package squad

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
	coresquad "hop.top/aps/internal/core/squad"
	"hop.top/kit/go/runtime/domain"
)

func setDryRunForTest(t *testing.T, enabled bool) {
	t.Helper()
	v := viper.New()
	v.Set("kit.dry_run", enabled)
	globals.SetViper(v)
	t.Cleanup(func() { globals.SetViper(nil) })
}

func writeProfileSecret(t *testing.T, profileID, line string) {
	t.Helper()
	dir, err := core.GetProfileDir(profileID)
	if err != nil {
		t.Fatalf("GetProfileDir(%q): %v", profileID, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets.env"), []byte(line+"\n"), 0o600); err != nil {
		t.Fatalf("write secrets.env: %v", err)
	}
}

func readProfileSecrets(t *testing.T, profileID string) string {
	t.Helper()
	dir, err := core.GetProfileDir(profileID)
	if err != nil {
		t.Fatalf("GetProfileDir(%q): %v", profileID, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "secrets.env"))
	if err != nil {
		t.Fatalf("read secrets.env: %v", err)
	}
	return string(data)
}

func writeCouncilDirFixture(t *testing.T, dir, squadID, description string) {
	t.Helper()
	profilesDir := filepath.Join(dir, "profiles")
	if err := os.MkdirAll(profilesDir, 0o755); err != nil {
		t.Fatalf("mkdir profiles: %v", err)
	}

	squadYAML := `id: ` + squadID + `
name: Council
type: enabling
domain: advisory
description: ` + description + `
members:
  - seat-a
  - seat-b
scope:
  operations:
    - read
    - analyze
exit_condition:
  target_squad: core-team
  criteria: Decisions delivered
  deadline: 2026-12-31T00:00:00Z
`
	if err := os.WriteFile(filepath.Join(dir, "squad.yaml"), []byte(squadYAML), 0o644); err != nil {
		t.Fatalf("write squad.yaml: %v", err)
	}

	seatA := `version: v1
source_id: seat-a
profile:
  id: seat-a
  display_name: Seat A
  type: agent
  description: First advisory seat
  runner:
    command:
      - echo
      - seat-a
    prompt_mode: arg
`
	seatB := `version: v1
source_id: seat-b
profile:
  id: seat-b
  display_name: Seat B
  type: agent
  description: Second advisory seat
  runner:
    command:
      - cat
    prompt_mode: stdin
`
	if err := os.WriteFile(filepath.Join(profilesDir, "seat-a.aps-profile.yaml"), []byte(seatA), 0o644); err != nil {
		t.Fatalf("write seat-a bundle: %v", err)
	}
	if err := os.WriteFile(filepath.Join(profilesDir, "seat-b.aps-profile.yaml"), []byte(seatB), 0o644); err != nil {
		t.Fatalf("write seat-b bundle: %v", err)
	}
}

func TestExportImport_TarGzAndYAMLRoundTripAndSecretsExcluded(t *testing.T) {
	useDataDir(t)
	createLocalProfile(t, "alice")
	createLocalProfile(t, "bob")

	const secretValue = "SECRET_NEVER_EXPORT_OR_IMPORT_12345"
	writeProfileSecret(t, "alice", "ANTHROPIC_API_KEY="+secretValue)

	mustRun(t,
		"create", "Ops Team",
		"--type", "platform",
		"--domain", "infra",
		"--description", "Core platform",
		"--members", "alice,bob",
		"--golden-path-defined",
		"--scope-op", "read,write",
	)

	workDir := t.TempDir()
	t.Chdir(workDir)

	// Default --out for tar.gz writes <id>.tar.gz in CWD and supports --format json.
	expJSON := mustRun(t, "export", "ops-team", "--format", "json")
	var expRes exportResult
	if err := json.Unmarshal([]byte(expJSON), &expRes); err != nil {
		t.Fatalf("export json: %v\n%s", err, expJSON)
	}
	if expRes.SquadID != "ops-team" || expRes.ArchiveFormat != archiveFormatTarGz || expRes.Path != "ops-team.tar.gz" || len(expRes.Profiles) != 2 {
		t.Fatalf("export json mismatch: %+v", expRes)
	}

	tarPath := filepath.Join(workDir, "ops-team.tar.gz")
	tarRaw, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatalf("read exported tar.gz: %v", err)
	}
	if bytes.Contains(tarRaw, []byte(secretValue)) {
		t.Fatal("tar.gz export leaked secret value")
	}

	// Default --out for yaml writes <id>.squad-bundle.yaml in CWD and supports --format yaml.
	expYAMLOut := mustRun(t, "export", "ops-team", "--archive-format", "yaml", "--format", "yaml")
	var expYAMLRes exportResult
	if err := yaml.Unmarshal([]byte(expYAMLOut), &expYAMLRes); err != nil {
		t.Fatalf("export yaml summary: %v\n%s", err, expYAMLOut)
	}
	if expYAMLRes.Path != "ops-team.squad-bundle.yaml" || expYAMLRes.ArchiveFormat != archiveFormatYAML {
		t.Fatalf("export yaml summary mismatch: %+v", expYAMLRes)
	}

	yamlPath := filepath.Join(workDir, "ops-team.squad-bundle.yaml")
	yamlRaw, err := os.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("read exported yaml: %v", err)
	}
	if bytes.Contains(yamlRaw, []byte(secretValue)) {
		t.Fatal("yaml export leaked secret value")
	}

	// --out - streams raw bundle bytes to stdout.
	stdoutYAML := mustRun(t, "export", "ops-team", "--archive-format", "yaml", "--out", "-")
	parsed, err := coresquad.ImportYAML(strings.NewReader(stdoutYAML))
	if err != nil {
		t.Fatalf("parse --out - yaml: %v", err)
	}
	if parsed.Squad.ID != "ops-team" || len(parsed.Profiles) != 2 {
		t.Fatalf("stdout bundle mismatch: %+v", parsed)
	}

	// Import tar.gz into a fresh data dir.
	freshTar := useDataDir(t)
	impJSON := mustRun(t, "import", tarPath, "--format", "json")
	var impRes importResult
	if err := json.Unmarshal([]byte(impJSON), &impRes); err != nil {
		t.Fatalf("import json: %v\n%s", err, impJSON)
	}
	if impRes.DryRun || impRes.SquadID != "ops-team" || impRes.SquadAction != importActionCreate || len(impRes.Profiles) != 2 {
		t.Fatalf("import json mismatch: %+v", impRes)
	}

	freshTar()
	sq, err := defaultManager.Get("ops-team")
	if err != nil {
		t.Fatalf("Get imported squad: %v", err)
	}
	if sq.Name != "Ops Team" || !sq.GoldenPathDefined || sq.Scope == nil || strings.Join(sq.Scope.Operations, ",") != "read,write" {
		t.Fatalf("imported squad mismatch: %+v", sq)
	}
	assertProfileSquad(t, "alice", "ops-team", true)
	assertProfileSquad(t, "bob", "ops-team", true)
	if strings.Contains(readProfileSecrets(t, "alice"), secretValue) {
		t.Fatal("imported profile secrets.env unexpectedly contained source secret")
	}

	// Import yaml bundle into another fresh data dir.
	freshYAML := useDataDir(t)
	mustRun(t, "import", yamlPath)
	freshYAML()
	if _, err := defaultManager.Get("ops-team"); err != nil {
		t.Fatalf("Get yaml-imported squad: %v", err)
	}
	assertProfileSquad(t, "alice", "ops-team", true)
	assertProfileSquad(t, "bob", "ops-team", true)
}

func TestExport_InvalidArchiveFormatReturnsExit2(t *testing.T) {
	useDataDir(t)
	_, _, err := runSquad(t, "export", "ops-team", "--archive-format", "zip")
	assertUsageExit2(t, err, "export with invalid --archive-format")
}

func TestImport_UnsupportedFileExtensionReturnsExit2(t *testing.T) {
	useDataDir(t)
	badFile := filepath.Join(t.TempDir(), "bundle.txt")
	if err := os.WriteFile(badFile, []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := runSquad(t, "import", badFile)
	assertUsageExit2(t, err, "import with unsupported extension")
}

func TestImport_DirectoryAndForceReimport(t *testing.T) {
	fresh := useDataDir(t)
	bundleDir := filepath.Join(t.TempDir(), "council")
	writeCouncilDirFixture(t, bundleDir, "council", "Initial advisory council")

	out := mustRun(t, "import", bundleDir, "--format", "json")
	var res importResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("import dir json: %v\n%s", err, out)
	}
	if res.SquadID != "council" || res.SquadAction != importActionCreate || len(res.Profiles) != 2 {
		t.Fatalf("import dir result mismatch: %+v", res)
	}

	fresh()
	orig, err := defaultManager.Get("council")
	if err != nil {
		t.Fatalf("Get council: %v", err)
	}
	if orig.ExitCondition == nil || orig.ExitCondition.SquadID != "council" {
		t.Fatalf("exit_condition squad_id not backfilled: %+v", orig.ExitCondition)
	}
	assertProfileSquad(t, "seat-a", "council", true)
	assertProfileSquad(t, "seat-b", "council", true)

	// Re-import without --force fails with conflict.
	_, _, err = runSquad(t, "import", bundleDir)
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("re-import without --force: got %v, want ErrConflict", err)
	}

	// Update directory fixture and re-import with --force.
	writeCouncilDirFixture(t, bundleDir, "council", "Updated advisory council")
	out2 := mustRun(t, "import", bundleDir, "--force", "--format", "json")
	var res2 importResult
	if err := json.Unmarshal([]byte(out2), &res2); err != nil {
		t.Fatalf("force re-import json: %v\n%s", err, out2)
	}
	if res2.SquadAction != importActionUpdate {
		t.Fatalf("force re-import squad_action = %q, want update", res2.SquadAction)
	}
	for _, p := range res2.Profiles {
		if p.Action != importActionOverwrite {
			t.Errorf("force re-import profile %q action = %q, want overwrite", p.ID, p.Action)
		}
	}

	fresh()
	updated, err := defaultManager.Get("council")
	if err != nil {
		t.Fatalf("Get council after force re-import: %v", err)
	}
	if updated.Description != "Updated advisory council" {
		t.Errorf("description = %q, want Updated advisory council", updated.Description)
	}
	if !updated.CreatedAt.Equal(orig.CreatedAt) {
		t.Errorf("CreatedAt changed on force update: got %v, want %v", updated.CreatedAt, orig.CreatedAt)
	}
}

func TestImport_DryRunMakesZeroWrites(t *testing.T) {
	useDataDir(t)
	dataDir, err := core.GetDataDir()
	if err != nil {
		t.Fatal(err)
	}

	bundleDir := filepath.Join(t.TempDir(), "council")
	writeCouncilDirFixture(t, bundleDir, "council", "Dry-run test")

	setDryRunForTest(t, true)
	out := mustRun(t, "import", bundleDir, "--format", "json")
	var res importResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("dry-run json: %v\n%s", err, out)
	}
	if !res.DryRun || res.SquadID != "council" || res.SquadAction != importActionCreate || len(res.Profiles) != 2 {
		t.Fatalf("dry-run result mismatch: %+v", res)
	}

	textOut := mustRun(t, "import", bundleDir)
	if !strings.Contains(textOut, "Dry run:") || !strings.Contains(textOut, "seat-a") {
		t.Errorf("dry-run text output unexpected:\n%s", textOut)
	}

	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dataDir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("dry-run wrote files to data dir: %v", entries)
	}
}

func TestImport_InvalidIDsRejectedBeforeForceDelete(t *testing.T) {
	t.Run("yaml bundle with invalid second profile preserves existing profile", func(t *testing.T) {
		useDataDir(t)
		if err := core.CreateProfile("alice", core.Profile{
			ID:          "alice",
			DisplayName: "Original Alice",
			Description: "must survive",
		}); err != nil {
			t.Fatal(err)
		}

		badBundle := `squad:
  id: good-squad
  name: Good Squad
  type: platform
  domain: infra
  members:
    - alice
profiles:
  - id: alice
    display_name: Replaced Alice
  - id: ../escape
    display_name: Evil
`
		bundlePath := filepath.Join(t.TempDir(), "bad.squad-bundle.yaml")
		if err := os.WriteFile(bundlePath, []byte(badBundle), 0o644); err != nil {
			t.Fatal(err)
		}

		if _, _, err := runSquad(t, "import", bundlePath, "--force"); err == nil {
			t.Fatal("expected invalid profile ID to fail")
		}

		alice, err := core.LoadProfile("alice")
		if err != nil {
			t.Fatalf("existing alice deleted despite invalid bundle: %v", err)
		}
		if alice.DisplayName != "Original Alice" || alice.Description != "must survive" {
			t.Fatalf("existing alice modified despite invalid bundle: %+v", alice)
		}
	})

	t.Run("directory with invalid squad ID preserves existing profile", func(t *testing.T) {
		useDataDir(t)
		if err := core.CreateProfile("seat-a", core.Profile{
			ID:          "seat-a",
			DisplayName: "Original Seat A",
		}); err != nil {
			t.Fatal(err)
		}

		badDir := filepath.Join(t.TempDir(), "bad-squad")
		writeCouncilDirFixture(t, badDir, "../escape", "Bad squad ID")

		if _, _, err := runSquad(t, "import", badDir, "--force"); err == nil {
			t.Fatal("expected invalid squad ID to fail")
		}

		seat, err := core.LoadProfile("seat-a")
		if err != nil {
			t.Fatalf("existing seat-a deleted despite invalid squad ID: %v", err)
		}
		if seat.DisplayName != "Original Seat A" {
			t.Fatalf("existing seat-a modified: %+v", seat)
		}
	})

	t.Run("directory with invalid profile bundle preserves existing profile", func(t *testing.T) {
		useDataDir(t)
		if err := core.CreateProfile("seat-a", core.Profile{
			ID:          "seat-a",
			DisplayName: "Original Seat A",
		}); err != nil {
			t.Fatal(err)
		}

		badDir := filepath.Join(t.TempDir(), "bad-profile")
		writeCouncilDirFixture(t, badDir, "council", "Bad profile ID")
		evilProfile := `version: v1
profile:
  id: ../escape
  display_name: Evil
`
		if err := os.WriteFile(filepath.Join(badDir, "profiles", "zz-evil.aps-profile.yaml"), []byte(evilProfile), 0o644); err != nil {
			t.Fatal(err)
		}

		if _, _, err := runSquad(t, "import", badDir, "--force"); err == nil {
			t.Fatal("expected invalid profile bundle ID to fail")
		}

		seat, err := core.LoadProfile("seat-a")
		if err != nil {
			t.Fatalf("existing seat-a deleted despite invalid sibling bundle: %v", err)
		}
		if seat.DisplayName != "Original Seat A" {
			t.Fatalf("existing seat-a modified: %+v", seat)
		}
	})
}

func TestImport_RejectsSizeOverCap(t *testing.T) {
	useDataDir(t)
	bigPath := filepath.Join(t.TempDir(), "huge.yaml")
	if err := os.WriteFile(bigPath, bytes.Repeat([]byte("a"), int(coresquad.MaxBundleSize)+1), 0o644); err != nil {
		t.Fatal(err)
	}

	_, _, err := runSquad(t, "import", bigPath)
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum size") {
		t.Fatalf("import oversized file: got err=%v, want size cap error", err)
	}
}
