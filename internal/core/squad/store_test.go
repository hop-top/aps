package squad

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestSquad(id string, members ...string) Squad {
	return Squad{ID: id, Name: id, Type: SquadTypePlatform, Domain: "ops", Members: members}
}

// Two managers over one dir simulate two processes.
func TestFileManager_PersistsAcrossInstances(t *testing.T) {
	dir := t.TempDir()
	a := NewFileManager(dir)
	if err := a.Create(newTestSquad("demo", "alice", "bob")); err != nil {
		t.Fatal(err)
	}

	b := NewFileManager(dir)
	got, err := b.Get("demo")
	if err != nil {
		t.Fatalf("second instance Get: %v", err)
	}
	if got.Domain != "ops" || len(got.Members) != 2 || got.CreatedAt.IsZero() {
		t.Errorf("round-trip mismatch: %+v", got)
	}
	if n := len(b.List()); n != 1 {
		t.Errorf("List len = %d, want 1", n)
	}
}

func TestFileManager_MutationsPersist(t *testing.T) {
	dir := t.TempDir()
	a := NewFileManager(dir)
	if err := a.Create(newTestSquad("demo", "alice")); err != nil {
		t.Fatal(err)
	}
	if err := a.AddMember("demo", "bob"); err != nil {
		t.Fatal(err)
	}
	if err := a.RemoveMember("demo", "alice"); err != nil {
		t.Fatal(err)
	}
	u := newTestSquad("demo", "bob")
	u.Domain = "infra"
	if err := a.Update(u); err != nil {
		t.Fatal(err)
	}

	b := NewFileManager(dir)
	got, err := b.Get("demo")
	if err != nil {
		t.Fatal(err)
	}
	if got.Domain != "infra" || len(got.Members) != 1 || got.Members[0] != "bob" {
		t.Errorf("mutations lost: %+v", got)
	}
	if err := a.Create(newTestSquad("demo")); err == nil {
		t.Error("duplicate create across instances should fail")
	}

	if _, err := os.Stat(filepath.Join(dir, "demo", "manifest.yaml")); err != nil {
		t.Fatalf("manifest should exist before delete: %v", err)
	}
	if err := b.Delete("demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Get("demo"); err == nil {
		t.Error("delete not visible to other instance")
	}
	if _, err := os.Stat(filepath.Join(dir, "demo")); !os.IsNotExist(err) {
		t.Errorf("squad directory should be gone: %v", err)
	}
}

func TestFileManager_RejectsPathTraversalID(t *testing.T) {
	dir := t.TempDir()
	if err := NewFileManager(dir).Create(newTestSquad("../evil")); err == nil {
		t.Error("expected error for traversal id")
	}
}

func TestFileManager_CorruptFileSurfaced(t *testing.T) {
	dir := t.TempDir()
	m := NewFileManager(dir)
	if err := m.Create(newTestSquad("ok", "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bad"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad", "manifest.yaml"), []byte(": : :\n\t-"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ListChecked(); err == nil {
		t.Error("expected load error")
	}
	// A mutation of an unrelated squad used to be refused here; that
	// pinned abort-on-first-bad-file, not a requirement. Isolation is
	// asserted in TestFileManager_CorruptSquadIsolated.
	if err := m.Create(newTestSquad("other", "a")); err != nil {
		t.Errorf("unrelated create must not be blocked: %v", err)
	}
}

func TestDefaultManager_HonoursDataPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APS_DATA_PATH", dir)
	if err := NewDefaultManager().Create(newTestSquad("demo", "a")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "squads", "demo", "manifest.yaml")); err != nil {
		t.Errorf("not under APS_DATA_PATH: %v", err)
	}
	if _, err := NewDefaultManager().Get("demo"); err != nil {
		t.Errorf("fresh default manager: %v", err)
	}
}

func TestFileManager_IDDirMismatchIsError(t *testing.T) {
	dir := t.TempDir()
	m := NewFileManager(dir)
	if err := m.Create(newTestSquad("alpha", "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "alpha"), filepath.Join(dir, "beta")); err != nil {
		t.Fatal(err)
	}
	_, err := m.ListChecked()
	if err == nil || !strings.Contains(err.Error(), "beta") {
		t.Errorf("want load error naming dir beta, got %v", err)
	}
}

func TestFileManager_SkipsDirWithoutManifestAndPlainFiles(t *testing.T) {
	dir := t.TempDir()
	m := NewFileManager(dir)
	if err := m.Create(newTestSquad("ok", "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "empty"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stray.yaml"), []byte("id: stray\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := m.ListChecked()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 || got[0].ID != "ok" {
		t.Errorf("got %+v", got)
	}
}

func TestFileManager_SaveWritesManifestInSquadDir(t *testing.T) {
	dir := t.TempDir()
	if err := NewFileManager(dir).Create(newTestSquad("demo", "a")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "demo", "manifest.yaml")); err != nil {
		t.Errorf("manifest missing: %v", err)
	}
	ents, _ := os.ReadDir(filepath.Join(dir, "demo"))
	if len(ents) != 1 {
		t.Errorf("leftover temp files: %v", ents)
	}
}

func TestFileManager_RoundTripScopeExitConditionAndContracts(t *testing.T) {
	dir := t.TempDir()
	deadline := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	completed := time.Date(2026, 11, 15, 10, 30, 0, 0, time.UTC)
	tb := 48 * time.Hour

	orig := Squad{
		ID:      "enable-ci",
		Name:    "Enable CI",
		Type:    SquadTypeEnabling,
		Domain:  "ci",
		Members: []string{"alice", "bob"},
		Scope: &ScopeRule{
			FilePatterns: []string{"*.go", ".github/**"},
			Operations:   []string{"read", "write"},
			Tools:        []string{"git", "go"},
			Secrets:      []string{"CI_TOKEN"},
			Networks:     []string{"internal"},
		},
		ExitCondition: &ExitCondition{
			SquadID:          "enable-ci",
			TargetSquad:      "app-team",
			Criteria:         "All repos migrated to new CI",
			Deadline:         deadline,
			HandoffArtifacts: []string{"runbook.md"},
			CompletedAt:      &completed,
			CompletionNote:   "done",
		},
		Contracts: []Contract{
			{
				ID:            "c1",
				ProviderSquad: "enable-ci",
				ConsumerSquad: "app-team",
				Mode:          ModeFacilitating,
				Version:       "1.0.0",
				InputSchema:   map[string]any{"repo": "string"},
				OutputSchema:  map[string]any{"status": "string"},
				Timebox:       &tb,
				ExitCondition: "CI live",
			},
		},
	}

	if err := NewFileManager(dir).Create(orig); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := NewFileManager(dir).Get("enable-ci")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Scope == nil || strings.Join(got.Scope.Operations, ",") != "read,write" ||
		strings.Join(got.Scope.Tools, ",") != "git,go" ||
		strings.Join(got.Scope.Networks, ",") != "internal" ||
		strings.Join(got.Scope.FilePatterns, ",") != "*.go,.github/**" ||
		strings.Join(got.Scope.Secrets, ",") != "CI_TOKEN" {
		t.Fatalf("Scope round-trip mismatch: %+v", got.Scope)
	}
	if got.ExitCondition == nil || got.ExitCondition.SquadID != "enable-ci" ||
		got.ExitCondition.TargetSquad != "app-team" ||
		got.ExitCondition.Criteria != "All repos migrated to new CI" ||
		!got.ExitCondition.Deadline.Equal(deadline) ||
		strings.Join(got.ExitCondition.HandoffArtifacts, ",") != "runbook.md" ||
		got.ExitCondition.CompletedAt == nil || !got.ExitCondition.CompletedAt.Equal(completed) ||
		got.ExitCondition.CompletionNote != "done" {
		t.Fatalf("ExitCondition round-trip mismatch: %+v", got.ExitCondition)
	}
	if len(got.Contracts) != 1 || got.Contracts[0].ID != "c1" ||
		got.Contracts[0].Timebox == nil || *got.Contracts[0].Timebox != tb ||
		got.Contracts[0].InputSchema["repo"] != "string" {
		t.Fatalf("Contracts round-trip mismatch: %+v", got.Contracts)
	}
}

func TestManager_DeepCopyIsolatesScopeExitConditionAndContracts(t *testing.T) {
	m := NewManager()
	deadline := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	completed := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	tb := 24 * time.Hour

	orig := Squad{
		ID:      "iso",
		Name:    "Iso",
		Type:    SquadTypeEnabling,
		Domain:  "d",
		Members: []string{"alice"},
		Scope: &ScopeRule{
			FilePatterns: []string{"a.go"},
			Operations:   []string{"read"},
			Tools:        []string{"git"},
			Secrets:      []string{"S1"},
			Networks:     []string{"net1"},
		},
		ExitCondition: &ExitCondition{
			SquadID:          "iso",
			TargetSquad:      "target",
			Criteria:         "orig",
			Deadline:         deadline,
			HandoffArtifacts: []string{"doc.md"},
			CompletedAt:      &completed,
		},
		Contracts: []Contract{
			{
				ID:            "c1",
				ProviderSquad: "iso",
				ConsumerSquad: "target",
				Mode:          ModeXaaS,
				Version:       "1.0",
				InputSchema:   map[string]any{"nested": map[string]any{"k": "v"}},
				OutputSchema:  map[string]any{"out": "ok"},
				Timebox:       &tb,
			},
		},
	}
	if err := m.Create(orig); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := m.Get("iso")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got.Scope.Operations[0] = "MUTATED"
	got.Scope.FilePatterns[0] = "MUTATED"
	got.Scope.Tools[0] = "MUTATED"
	got.Scope.Secrets[0] = "MUTATED"
	got.Scope.Networks[0] = "MUTATED"
	got.ExitCondition.Criteria = "MUTATED"
	got.ExitCondition.HandoffArtifacts[0] = "MUTATED"
	*got.ExitCondition.CompletedAt = time.Time{}
	got.Contracts[0].ProviderSquad = "MUTATED"
	*got.Contracts[0].Timebox = 0
	got.Contracts[0].InputSchema["nested"].(map[string]any)["k"] = "MUTATED"
	got.Contracts[0].OutputSchema["out"] = "MUTATED"

	listed, err := m.ListChecked()
	if err != nil || len(listed) != 1 {
		t.Fatalf("ListChecked: %v len=%d", err, len(listed))
	}
	listed[0].Scope.Operations[0] = "LIST_MUTATED"
	listed[0].ExitCondition.Criteria = "LIST_MUTATED"
	listed[0].Contracts[0].ID = "LIST_MUTATED"

	fresh, err := m.Get("iso")
	if err != nil {
		t.Fatalf("second Get: %v", err)
	}
	if fresh.Scope.Operations[0] != "read" || fresh.Scope.FilePatterns[0] != "a.go" ||
		fresh.Scope.Tools[0] != "git" || fresh.Scope.Secrets[0] != "S1" ||
		fresh.Scope.Networks[0] != "net1" {
		t.Errorf("Get/ListChecked leaked Scope mutation: %+v", fresh.Scope)
	}
	if fresh.ExitCondition.Criteria != "orig" || fresh.ExitCondition.HandoffArtifacts[0] != "doc.md" ||
		!fresh.ExitCondition.CompletedAt.Equal(completed) {
		t.Errorf("Get/ListChecked leaked ExitCondition mutation: %+v", fresh.ExitCondition)
	}
	if fresh.Contracts[0].ID != "c1" || fresh.Contracts[0].ProviderSquad != "iso" ||
		*fresh.Contracts[0].Timebox != tb ||
		fresh.Contracts[0].InputSchema["nested"].(map[string]any)["k"] != "v" ||
		fresh.Contracts[0].OutputSchema["out"] != "ok" {
		t.Errorf("Get/ListChecked leaked Contracts mutation: %+v", fresh.Contracts[0])
	}
}
