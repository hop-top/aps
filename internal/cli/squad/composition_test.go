package squad

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"hop.top/aps/internal/core"
	coresquad "hop.top/aps/internal/core/squad"
)

func TestParseSquadRefSpec(t *testing.T) {
	cases := []struct {
		raw     string
		want    coresquad.SquadRef
		wantErr bool
	}{
		{
			raw:  "eng",
			want: coresquad.SquadRef{Squad: "eng"},
		},
		{
			raw:  "exec/eng:include=alice,bob",
			want: coresquad.SquadRef{Squad: "exec/eng", Include: []string{"alice", "bob"}},
		},
		{
			raw:  "eng:exclude=carol:include=alice,bob",
			want: coresquad.SquadRef{Squad: "eng", Include: []string{"alice", "bob"}, Exclude: []string{"carol"}},
		},
		{raw: "", wantErr: true},
		{raw: ":include=alice", wantErr: true},
		{raw: "eng:include=", wantErr: true},
		{raw: "eng:include=alice,", wantErr: true},
		{raw: "eng:exclude=,", wantErr: true},
		{raw: "eng:include=a:include=b", wantErr: true},
		{raw: "eng:exclude=a:exclude=b", wantErr: true},
		{raw: "eng:only=alice", wantErr: true},
		{raw: "eng:bogus", wantErr: true},
		{raw: "eng//sub", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			got, err := parseSquadRefSpec(tc.raw)
			if tc.wantErr {
				assertUsageExit2(t, err, tc.raw)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCreateAndEdit_SquadRefsValidationAndShow(t *testing.T) {
	fresh := useDataDir(t)

	mustRun(t, "create", "Eng", "--type", "stream-aligned", "--domain", "eng", "--members", "alice,bob,carol")
	mustRun(t, "create", "QA", "--type", "enabling", "--domain", "qa", "--members", "dana,erin")

	// Create composed squad using --ref with include/exclude.
	out := mustRun(t,
		"create", "Exec",
		"--type", "stream-aligned",
		"--domain", "org",
		"--members", "ceo",
		"--ref", "eng:include=alice,bob",
		"--ref", "qa:exclude=erin",
		"--format", "json",
	)
	var rec map[string]any
	if err := json.Unmarshal([]byte(out), &rec); err != nil {
		t.Fatalf("create json: %v\n%s", err, out)
	}
	wantMembers := []any{"ceo", "alice", "bob", "dana"}
	if !reflect.DeepEqual(rec["members"], wantMembers) {
		t.Errorf("members = %v, want %v", rec["members"], wantMembers)
	}
	if !reflect.DeepEqual(rec["direct_members"], []any{"ceo"}) {
		t.Errorf("direct_members = %v, want [ceo]", rec["direct_members"])
	}
	if rec["squad_refs"] == nil {
		t.Errorf("expected squad_refs in json output: %v", rec)
	}

	// Human show displays effective members, direct members, and references.
	showText := mustRun(t, "show", "exec")
	for _, want := range []string{"Members:     ceo, alice, bob, dana", "Direct:      ceo", "References:"} {
		if !strings.Contains(showText, want) {
			t.Errorf("show text missing %q:\n%s", want, showText)
		}
	}

	// Invalid --ref on create fails without leaving a manifest behind.
	if _, _, err := runSquad(t, "create", "Bad Ref", "--type", "stream-aligned", "--domain", "d", "--ref", "missing-squad"); err == nil {
		t.Fatal("expected error for missing ref target")
	}
	if _, err := defaultManager.Get("bad-ref"); err == nil {
		t.Fatal("failed create left corrupt manifest behind")
	}
	if _, _, err := runSquad(t, "create", "Bad Inc", "--type", "stream-aligned", "--domain", "d", "--ref", "eng:include=ghost"); err == nil {
		t.Fatal("expected error for invalid include selector")
	}
	if _, err := defaultManager.Get("bad-inc"); err == nil {
		t.Fatal("failed create with bad include left manifest behind")
	}
	if _, _, err := runSquad(t, "create", "Self Loop", "--type", "stream-aligned", "--domain", "d", "--ref", "self-loop"); err == nil {
		t.Fatal("expected cycle error for self-referencing create")
	}

	// Edit --add-ref updates existing ref for same target; cycle is rejected before write.
	mustRun(t, "edit", "exec", "--add-ref", "eng:include=carol")
	fresh()
	gotExec, err := defaultManager.Resolve("exec")
	if err != nil {
		t.Fatalf("Resolve(exec): %v", err)
	}
	if !reflect.DeepEqual(gotExec.EffectiveMembers, []string{"ceo", "carol", "dana"}) {
		t.Errorf("after edit --add-ref, EffectiveMembers = %v, want [ceo carol dana]", gotExec.EffectiveMembers)
	}

	// Adding eng -> exec would form a cycle and must fail without persisting.
	if _, _, err := runSquad(t, "edit", "eng", "--add-ref", "exec"); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
	fresh()
	engAfter, err := defaultManager.Get("eng")
	if err != nil {
		t.Fatal(err)
	}
	if len(engAfter.SquadRefs) != 0 {
		t.Fatalf("cycle edit persisted refs on eng: %+v", engAfter.SquadRefs)
	}

	// --remove-ref and --clear-refs.
	mustRun(t, "edit", "exec", "--remove-ref", "qa")
	fresh()
	gotAfterRemove, err := defaultManager.ResolveEffectiveMembers("exec")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotAfterRemove, []string{"ceo", "carol"}) {
		t.Errorf("after --remove-ref, EffectiveMembers = %v, want [ceo carol]", gotAfterRemove)
	}

	mustRun(t, "edit", "exec", "--clear-refs")
	fresh()
	gotAfterClear, err := defaultManager.ResolveEffectiveMembers("exec")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotAfterClear, []string{"ceo"}) {
		t.Errorf("after --clear-refs, EffectiveMembers = %v, want [ceo]", gotAfterClear)
	}
}

func TestShowAndList_InlineSubSquads(t *testing.T) {
	useDataDir(t)

	err := defaultManager.Create(coresquad.Squad{
		ID:      "exec",
		Name:    "Exec",
		Type:    coresquad.SquadTypeStream,
		Domain:  "org",
		Members: []string{"ceo"},
		Scope:   &coresquad.ScopeRule{Operations: []string{"read", "write"}, Tools: []string{"git"}},
		SubSquads: []coresquad.Squad{
			{
				ID:      "eng-pod",
				Name:    "Eng Pod",
				Type:    coresquad.SquadTypeStream,
				Domain:  "eng",
				Members: []string{"alice", "bob"},
				Scope:   &coresquad.ScopeRule{Operations: []string{"read"}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Show inline sub-squad by canonical path.
	subJSON := mustRun(t, "show", "exec/eng-pod", "--format", "json")
	var subRec map[string]any
	if err := json.Unmarshal([]byte(subJSON), &subRec); err != nil {
		t.Fatalf("sub show json: %v\n%s", err, subJSON)
	}
	if subRec["id"] != "exec/eng-pod" {
		t.Errorf("sub id = %v, want exec/eng-pod", subRec["id"])
	}
	scopeMap, ok := subRec["scope"].(map[string]any)
	if !ok || !reflect.DeepEqual(scopeMap["operations"], []any{"read"}) || !reflect.DeepEqual(scopeMap["tools"], []any{"git"}) {
		t.Errorf("sub effective scope = %#v", subRec["scope"])
	}

	// Show parent human view includes Sub-squads line.
	parentText := mustRun(t, "show", "exec")
	if !strings.Contains(parentText, "Sub-squads:  exec/eng-pod") {
		t.Errorf("parent show missing Sub-squads line:\n%s", parentText)
	}

	// Default list excludes inline sub-squad rows but uses effective members.
	var rows []map[string]any
	if err := json.Unmarshal([]byte(mustRun(t, "list", "--format", "json")), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["id"] != "exec" || rows[0]["member_count"] != float64(3) {
		t.Fatalf("default list rows = %v", rows)
	}

	// --member matches effective members.
	var memberRows []map[string]any
	if err := json.Unmarshal([]byte(mustRun(t, "list", "--member", "alice", "--format", "json")), &memberRows); err != nil {
		t.Fatal(err)
	}
	if len(memberRows) != 1 || memberRows[0]["id"] != "exec" {
		t.Fatalf("list --member alice rows = %v", memberRows)
	}

	// --include-subs includes inline sub-squad rows.
	var withSubs []map[string]any
	if err := json.Unmarshal([]byte(mustRun(t, "list", "--include-subs", "--format", "json")), &withSubs); err != nil {
		t.Fatal(err)
	}
	if len(withSubs) != 2 || withSubs[0]["id"] != "exec" || withSubs[1]["id"] != "exec/eng-pod" {
		t.Fatalf("list --include-subs rows = %v", withSubs)
	}
}

func TestCheck_ComposedSquadsAndBrokenRefs(t *testing.T) {
	t.Run("stream squad composed only via sub_squads passes stream-independent", func(t *testing.T) {
		useDataDir(t)
		if err := defaultManager.Create(coresquad.Squad{
			ID:     "composed-stream",
			Name:   "Composed Stream",
			Type:   coresquad.SquadTypeStream,
			Domain: "product",
			SubSquads: []coresquad.Squad{
				{ID: "pod", Name: "Pod", Type: coresquad.SquadTypeStream, Domain: "pod", Members: []string{"alice"}},
			},
		}); err != nil {
			t.Fatal(err)
		}
		out, _, err := runSquad(t, "check", "--format", "json")
		if err != nil {
			t.Fatalf("check failed: %v\n%s", err, out)
		}
		var rows []checkRow
		if err := json.Unmarshal([]byte(out), &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 8 {
			t.Fatalf("check rows = %d, want 8", len(rows))
		}
	})

	t.Run("broken squad ref causes check to fail non-zero", func(t *testing.T) {
		useDataDir(t)
		dir, err := squadsDirForTest(t)
		if err != nil {
			t.Fatal(err)
		}
		sqDir := filepath.Join(dir, "broken-ref")
		if err := os.MkdirAll(sqDir, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `id: broken-ref
name: Broken Ref
type: stream-aligned
domain: d
squad_refs:
  - squad: does-not-exist
`
		if err := os.WriteFile(filepath.Join(sqDir, "manifest.yaml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		_, _, err = runSquad(t, "check")
		if err == nil || !strings.Contains(err.Error(), "broken-ref") {
			t.Fatalf("expected error naming broken-ref, got %v", err)
		}
	})
}

func TestRun_ComposedAndSubSquadDryRun(t *testing.T) {
	useDataDir(t)
	for _, id := range []string{"alice", "bob"} {
		if err := core.CreateProfile(id, core.Profile{ID: id, DisplayName: id}); err != nil {
			t.Fatalf("create profile %s: %v", id, err)
		}
	}
	if err := defaultManager.Create(coresquad.Squad{
		ID: "parent", Name: "Parent", Type: coresquad.SquadTypeStream, Domain: "d",
		Members: []string{"alice"},
		SubSquads: []coresquad.Squad{
			{ID: "child", Name: "Child", Type: coresquad.SquadTypeStream, Domain: "d", Members: []string{"bob"}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	out := mustRun(t, "run", "parent/child", "--format", "json", "--", "echo", "hi")
	var report squadRunReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("run json: %v\n%s", err, out)
	}
	if report.Squad != "parent/child" || len(report.Results) != 1 || report.Results[0].ProfileID != "bob" {
		t.Fatalf("unexpected run report: %+v", report)
	}
}
