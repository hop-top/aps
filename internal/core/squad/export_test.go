package squad

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
	"hop.top/aps/internal/core"
)

func setupExportFixture(t *testing.T) (*Manager, string) {
	t.Helper()
	dataDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", dataDir)

	alice := core.Profile{
		ID:          "alice",
		DisplayName: "Alice",
		Description: "Lead engineer",
		Runner: &core.RunnerConfig{
			Command:    []string{"claude", "-p"},
			PromptMode: core.RunnerPromptModeArg,
		},
	}
	bob := core.Profile{
		ID:          "bob",
		DisplayName: "Bob",
		Description: "Reviewer",
		Runner: &core.RunnerConfig{
			Command:    []string{"codex", "exec"},
			PromptMode: core.RunnerPromptModeStdin,
		},
	}
	for _, p := range []core.Profile{alice, bob} {
		if err := core.CreateProfile(p.ID, p); err != nil {
			t.Fatalf("create profile %q: %v", p.ID, err)
		}
	}

	// Plant a secret value in alice's secrets.env to prove it is never exported.
	aliceDir, err := core.GetProfileDir("alice")
	if err != nil {
		t.Fatalf("GetProfileDir: %v", err)
	}
	const secretSentinel = "SUPER_SECRET_TOKEN_VALUE_987654"
	if err := os.WriteFile(filepath.Join(aliceDir, "secrets.env"), []byte("API_KEY="+secretSentinel+"\n"), 0o600); err != nil {
		t.Fatalf("write secrets.env: %v", err)
	}

	mgr := NewDefaultManager()
	deadline := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	sq := Squad{
		ID:          "alpha-team",
		Name:        "Alpha Team",
		Type:        SquadTypeEnabling,
		Domain:      "advisory",
		Description: "Multi-seat advisory squad",
		Members:     []string{"alice", "bob"},
		Scope: &ScopeRule{
			Operations: []string{"read", "analyze"},
			Tools:      []string{"git"},
		},
		ExitCondition: &ExitCondition{
			SquadID:     "alpha-team",
			TargetSquad: "core-team",
			Criteria:    "Adoption complete",
			Deadline:    deadline,
		},
	}
	if err := mgr.Create(sq); err != nil {
		t.Fatalf("create squad: %v", err)
	}

	return mgr, secretSentinel
}

func TestExportImport_TarGzAndYAMLRoundTrip(t *testing.T) {
	mgr, secretSentinel := setupExportFixture(t)

	tarBytes, err := Export(mgr, "alpha-team")
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if bytes.Contains(tarBytes, []byte(secretSentinel)) {
		t.Fatal("tar.gz export leaked secret value")
	}

	yamlBytes, err := ExportYAML(mgr, "alpha-team")
	if err != nil {
		t.Fatalf("ExportYAML: %v", err)
	}
	if bytes.Contains(yamlBytes, []byte(secretSentinel)) {
		t.Fatal("yaml export leaked secret value")
	}

	tarBundle, err := Import(bytes.NewReader(tarBytes))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	yamlBundle, err := ImportYAML(bytes.NewReader(yamlBytes))
	if err != nil {
		t.Fatalf("ImportYAML: %v", err)
	}

	for name, b := range map[string]*ExportBundle{"tar.gz": tarBundle, "yaml": yamlBundle} {
		if b.Squad.ID != "alpha-team" || b.Squad.Name != "Alpha Team" || b.Squad.Type != SquadTypeEnabling {
			t.Errorf("%s squad metadata mismatch: %+v", name, b.Squad)
		}
		if b.Squad.Scope == nil || strings.Join(b.Squad.Scope.Operations, ",") != "read,analyze" {
			t.Errorf("%s scope mismatch: %+v", name, b.Squad.Scope)
		}
		if b.Squad.ExitCondition == nil || b.Squad.ExitCondition.TargetSquad != "core-team" {
			t.Errorf("%s exit condition mismatch: %+v", name, b.Squad.ExitCondition)
		}
		if len(b.Profiles) != 2 || b.Profiles[0].ID != "alice" || b.Profiles[1].ID != "bob" {
			t.Fatalf("%s profiles mismatch: %+v", name, b.Profiles)
		}
		if b.Profiles[0].Runner == nil || strings.Join(b.Profiles[0].Runner.Command, " ") != "claude -p" {
			t.Errorf("%s alice runner mismatch: %+v", name, b.Profiles[0].Runner)
		}
		if b.Profiles[1].Runner == nil || b.Profiles[1].Runner.PromptMode != core.RunnerPromptModeStdin {
			t.Errorf("%s bob runner mismatch: %+v", name, b.Profiles[1].Runner)
		}
	}
}

func TestImport_RejectsSizeOverCap(t *testing.T) {
	oversized := bytes.Repeat([]byte("a"), int(MaxBundleSize)+1)

	if _, err := ImportYAML(bytes.NewReader(oversized)); err == nil || !strings.Contains(err.Error(), "exceeds maximum size") {
		t.Fatalf("ImportYAML oversized: got err=%v, want size limit error", err)
	}

	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	if err := tw.WriteHeader(&tar.Header{
		Name: bundleFileName,
		Size: int64(len(oversized)),
		Mode: 0o644,
	}); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	if _, err := tw.Write(oversized); err != nil {
		t.Fatalf("write tar body: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}

	if _, err := Import(bytes.NewReader(buf.Bytes())); err == nil || !strings.Contains(err.Error(), "exceeds maximum size") {
		t.Fatalf("Import oversized tarball: got err=%v, want size limit error", err)
	}
}

func TestValidateExportBundle_RejectsInvalidIDs(t *testing.T) {
	validSquad := Squad{
		ID:      "good-squad",
		Name:    "Good Squad",
		Type:    SquadTypePlatform,
		Domain:  "infra",
		Members: []string{"alice"},
	}
	validProfile := &core.Profile{ID: "alice", DisplayName: "Alice"}

	cases := []struct {
		name   string
		bundle *ExportBundle
	}{
		{
			name:   "nil bundle",
			bundle: nil,
		},
		{
			name: "traversal squad id",
			bundle: &ExportBundle{
				Squad:    Squad{ID: "../escape", Name: "Bad", Type: SquadTypePlatform, Domain: "d"},
				Profiles: []*core.Profile{validProfile},
			},
		},
		{
			name: "reserved squad id",
			bundle: &ExportBundle{
				Squad:    Squad{ID: "CON", Name: "Bad", Type: SquadTypePlatform, Domain: "d"},
				Profiles: []*core.Profile{validProfile},
			},
		},
		{
			name: "traversal profile id",
			bundle: &ExportBundle{
				Squad:    validSquad,
				Profiles: []*core.Profile{validProfile, {ID: "../evil", DisplayName: "Evil"}},
			},
		},
		{
			name: "reserved profile id",
			bundle: &ExportBundle{
				Squad:    validSquad,
				Profiles: []*core.Profile{{ID: "NUL", DisplayName: "Reserved"}},
			},
		},
		{
			name: "duplicate profile id",
			bundle: &ExportBundle{
				Squad:    validSquad,
				Profiles: []*core.Profile{validProfile, {ID: "alice", DisplayName: "Dup"}},
			},
		},
		{
			name: "nil profile entry",
			bundle: &ExportBundle{
				Squad:    validSquad,
				Profiles: []*core.Profile{nil},
			},
		},
		{
			name: "invalid runner prompt mode",
			bundle: &ExportBundle{
				Squad: validSquad,
				Profiles: []*core.Profile{{
					ID:          "alice",
					DisplayName: "Alice",
					Runner:      &core.RunnerConfig{Command: []string{"echo"}, PromptMode: "bogus"},
				}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateExportBundle(tc.bundle); err == nil {
				t.Fatalf("ValidateExportBundle(%s): expected error, got nil", tc.name)
			}
			if tc.bundle == nil {
				return
			}
			raw, err := yaml.Marshal(tc.bundle)
			if err != nil {
				t.Fatalf("marshal test bundle: %v", err)
			}
			if _, err := ImportYAML(bytes.NewReader(raw)); err == nil {
				t.Fatalf("ImportYAML(%s): expected validation error, got nil", tc.name)
			}
		})
	}
}

func TestImport_MissingBundleEntryReturnsError(t *testing.T) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	body := []byte("hello")
	if err := tw.WriteHeader(&tar.Header{Name: "other.txt", Size: int64(len(body)), Mode: 0o644}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := Import(bytes.NewReader(buf.Bytes())); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("Import missing entry: got err=%v, want not found", err)
	}
}
