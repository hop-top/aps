package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"hop.top/aps/internal/cli/listing"
	clisquad "hop.top/aps/internal/cli/squad"
	"hop.top/aps/internal/core"
	coresquad "hop.top/aps/internal/core/squad"
)

func listFieldsFixtures() []core.Profile {
	return []core.Profile{
		{ID: "owner-1", DisplayName: "Owner", Type: "human", Email: "owner@example.test"},
		{ID: "bot-1", DisplayName: "Bot", Email: "bot@example.test", ReportsTo: "owner-1"},
	}
}

func isolateAPSData(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("APS_DATA_PATH", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
}

func renderListRows(t *testing.T, format string, profiles []core.Profile) string {
	t.Helper()
	rows := make([]profileSummaryRow, 0, len(profiles))
	for _, p := range profiles {
		rows = append(rows, profileToSummaryRow(p))
	}
	var buf bytes.Buffer
	if err := listing.RenderList(&buf, format, rows); err != nil {
		t.Fatalf("RenderList(%q): %v", format, err)
	}
	return buf.String()
}

// TestProfileListJSONCarriesTypeAndReportsTo pins list/show agreement
// on type and reports_to: same keys, same presence when unset.
func TestProfileListJSONCarriesTypeAndReportsTo(t *testing.T) {
	isolateAPSData(t)
	profiles := listFieldsFixtures()

	var rows []map[string]any
	if err := json.Unmarshal([]byte(renderListRows(t, "json", profiles)), &rows); err != nil {
		t.Fatalf("list JSON not parseable: %v", err)
	}
	if len(rows) != len(profiles) {
		t.Fatalf("rows = %d, want %d", len(rows), len(profiles))
	}
	for i := range profiles {
		p := profiles[i]
		var show map[string]any
		if err := json.Unmarshal([]byte(renderShow(t, "json", &p)), &show); err != nil {
			t.Fatalf("show JSON not parseable: %v", err)
		}
		for _, key := range []string{"type", "reports_to"} {
			sv, sok := show[key]
			lv, lok := rows[i][key]
			if sok != lok || sv != lv {
				t.Errorf("%s %s: list=(%v,%v) show=(%v,%v)", p.ID, key, lv, lok, sv, sok)
			}
		}
	}
	if rows[0]["type"] != "human" {
		t.Errorf("owner-1 type = %v, want human", rows[0]["type"])
	}
	if rows[1]["reports_to"] != "owner-1" {
		t.Errorf("bot-1 reports_to = %v, want owner-1", rows[1]["reports_to"])
	}
}

func TestProfileListYAMLCarriesTypeAndReportsTo(t *testing.T) {
	isolateAPSData(t)
	var rows []map[string]any
	if err := yaml.Unmarshal([]byte(renderListRows(t, "yaml", listFieldsFixtures())), &rows); err != nil {
		t.Fatalf("list YAML not parseable: %v", err)
	}
	if rows[0]["type"] != "human" {
		t.Errorf("owner-1 type = %v, want human", rows[0]["type"])
	}
	if rows[1]["reports_to"] != "owner-1" {
		t.Errorf("bot-1 reports_to = %v, want owner-1", rows[1]["reports_to"])
	}
}

// TestProfileListTableOmitsTypeAndReportsTo keeps the default table
// layout unchanged.
func TestProfileListTableOmitsTypeAndReportsTo(t *testing.T) {
	isolateAPSData(t)
	out := renderListRows(t, "table", listFieldsFixtures())
	for _, hdr := range []string{"TYPE", "REPORTS"} {
		if strings.Contains(strings.ToUpper(out), hdr) {
			t.Errorf("table output unexpectedly contains %q:\n%s", hdr, out)
		}
	}
}

func runProfileListWithSquad(t *testing.T, squadID string) []string {
	t.Helper()
	prevSquad, _ := profileListCmd.Flags().GetString("squad")
	t.Cleanup(func() {
		_ = profileListCmd.Flags().Set("squad", prevSquad)
	})
	if err := profileListCmd.Flags().Set("squad", squadID); err != nil {
		t.Fatalf("set --squad: %v", err)
	}
	out, stderr := runProfileList(t, "json")
	if stderr != "" {
		t.Fatalf("unexpected stderr: %q", stderr)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("parse list JSON: %v\n%s", err, out)
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		id, _ := r["id"].(string)
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func runSquadCLI(t *testing.T, args ...string) {
	t.Helper()
	cmd := clisquad.NewSquadCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("aps squad %v: %v", args, err)
	}
}

// TestProfileListSquadFilter verifies `--squad` matches profiles via
// authoritative squad membership as well as profile.Squads, and stays
// consistent across squad member additions, removals, and deletion.
func TestProfileListSquadFilter(t *testing.T) {
	isolateAPSData(t)
	for _, p := range []core.Profile{
		{ID: "alice", DisplayName: "Alice"},
		{ID: "bob", DisplayName: "Bob"},
		{ID: "carol", DisplayName: "Carol", Squads: []string{"legacy-only"}},
	} {
		if err := core.CreateProfile(p.ID, p); err != nil {
			t.Fatalf("create profile %q: %v", p.ID, err)
		}
	}

	// Pre-existing squad manifest without profile.Squads populated on alice.
	if err := coresquad.NewDefaultManager().Create(coresquad.Squad{
		ID:      "alpha",
		Name:    "Alpha",
		Type:    coresquad.SquadTypeStream,
		Domain:  "core",
		Members: []string{"alice"},
	}); err != nil {
		t.Fatalf("create squad alpha: %v", err)
	}
	if got := strings.Join(runProfileListWithSquad(t, "alpha"), ","); got != "alice" {
		t.Fatalf("--squad alpha before add = %q, want alice", got)
	}

	// Adding bob via squad CLI must surface bob in profile list --squad without
	// pre-populating bob's profile.Squads.
	runSquadCLI(t, "members", "add", "alpha", "bob")
	if got := strings.Join(runProfileListWithSquad(t, "alpha"), ","); got != "alice,bob" {
		t.Fatalf("--squad alpha after add = %q, want alice,bob", got)
	}

	// Squad absent from disk still matches profile.Squads cleanly.
	if got := strings.Join(runProfileListWithSquad(t, "legacy-only"), ","); got != "carol" {
		t.Fatalf("--squad legacy-only = %q, want carol", got)
	}

	// Unknown squad with no profile.Squads matches returns empty cleanly.
	if got := runProfileListWithSquad(t, "no-such-squad"); len(got) != 0 {
		t.Fatalf("--squad no-such-squad = %v, want empty", got)
	}

	// Removing bob drops bob from --squad alpha.
	runSquadCLI(t, "members", "remove", "alpha", "bob")
	if got := strings.Join(runProfileListWithSquad(t, "alpha"), ","); got != "alice" {
		t.Fatalf("--squad alpha after remove = %q, want alice", got)
	}

	// Deleting alpha clears membership from both squad store and local profiles.
	runSquadCLI(t, "delete", "alpha")
	if got := runProfileListWithSquad(t, "alpha"); len(got) != 0 {
		t.Fatalf("--squad alpha after delete = %v, want empty", got)
	}
}

func TestProfileListSquadFilter_ComposedAndSubSquad(t *testing.T) {
	isolateAPSData(t)
	for _, p := range []core.Profile{
		{ID: "alice", DisplayName: "Alice"},
		{ID: "bob", DisplayName: "Bob"},
		{ID: "carol", DisplayName: "Carol"},
	} {
		if err := core.CreateProfile(p.ID, p); err != nil {
			t.Fatalf("create profile %q: %v", p.ID, err)
		}
	}

	mgr := coresquad.NewDefaultManager()
	if err := mgr.Create(coresquad.Squad{
		ID: "base", Name: "Base", Type: coresquad.SquadTypeStream, Domain: "d",
		Members: []string{"bob", "carol"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Create(coresquad.Squad{
		ID: "exec", Name: "Exec", Type: coresquad.SquadTypeStream, Domain: "d",
		Members: []string{"alice"},
		SubSquads: []coresquad.Squad{
			{ID: "pod", Name: "Pod", Type: coresquad.SquadTypeStream, Domain: "d", Members: []string{"bob"}},
		},
		SquadRefs: []coresquad.SquadRef{
			{Squad: "base", Include: []string{"carol"}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(runProfileListWithSquad(t, "exec"), ","); got != "alice,bob,carol" {
		t.Fatalf("--squad exec = %q, want alice,bob,carol", got)
	}
	if got := strings.Join(runProfileListWithSquad(t, "exec/pod"), ","); got != "bob" {
		t.Fatalf("--squad exec/pod = %q, want bob", got)
	}
}
