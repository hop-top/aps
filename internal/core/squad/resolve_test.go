package squad

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"hop.top/aps/internal/core"
)

func TestSquadValidate_Composition(t *testing.T) {
	t.Run("empty members allowed with sub_squads", func(t *testing.T) {
		s := Squad{
			ID:     "exec",
			Name:   "Exec",
			Type:   SquadTypeStream,
			Domain: "org",
			SubSquads: []Squad{
				{ID: "eng", Name: "Eng", Type: SquadTypeStream, Domain: "eng", Members: []string{"alice"}},
			},
		}
		if err := s.Validate(); err != nil {
			t.Fatalf("expected valid squad with sub_squads, got %v", err)
		}
	})

	t.Run("empty members allowed with squad_refs", func(t *testing.T) {
		s := Squad{
			ID:        "council",
			Name:      "Council",
			Type:      SquadTypeStream,
			Domain:    "advisory",
			SquadRefs: []SquadRef{{Squad: "eng", Include: []string{"alice"}}},
		}
		if err := s.Validate(); err != nil {
			t.Fatalf("expected valid squad with squad_refs, got %v", err)
		}
	})

	t.Run("all three empty fails", func(t *testing.T) {
		s := Squad{ID: "empty", Name: "Empty", Type: SquadTypeStream, Domain: "d"}
		err := s.Validate()
		if err == nil || !strings.Contains(err.Error(), "at least one member") {
			t.Fatalf("got err=%v, want at least one member error", err)
		}
	})

	t.Run("sub_squad id with slash rejected", func(t *testing.T) {
		s := Squad{
			ID:     "parent",
			Name:   "Parent",
			Type:   SquadTypeStream,
			Domain: "d",
			SubSquads: []Squad{
				{ID: "bad/id", Name: "Bad", Type: SquadTypeStream, Domain: "d", Members: []string{"alice"}},
			},
		}
		if err := s.Validate(); err == nil {
			t.Fatal("expected error for sub-squad ID containing '/'")
		}
	})

	t.Run("duplicate sibling sub_squad ids rejected", func(t *testing.T) {
		s := Squad{
			ID:     "parent",
			Name:   "Parent",
			Type:   SquadTypeStream,
			Domain: "d",
			SubSquads: []Squad{
				{ID: "pod", Name: "Pod 1", Type: SquadTypeStream, Domain: "d", Members: []string{"alice"}},
				{ID: "pod", Name: "Pod 2", Type: SquadTypeStream, Domain: "d", Members: []string{"bob"}},
			},
		}
		if err := s.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("got err=%v, want duplicate sub-squad error", err)
		}
	})

	t.Run("blank ref squad or blank include/exclude rejected", func(t *testing.T) {
		cases := []SquadRef{
			{Squad: "   "},
			{Squad: "eng", Include: []string{"alice", "  "}},
			{Squad: "eng", Exclude: []string{""}},
		}
		for _, ref := range cases {
			s := Squad{
				ID:        "c",
				Name:      "C",
				Type:      SquadTypeStream,
				Domain:    "d",
				SquadRefs: []SquadRef{ref},
			}
			if err := s.Validate(); err == nil {
				t.Errorf("expected validation error for ref %+v", ref)
			}
		}
	})
}

func TestResolve_InlineSubSquadsAndScopeIntersection(t *testing.T) {
	mgr := NewFileManager(filepath.Join(t.TempDir(), "squads"))
	root := Squad{
		ID:      "exec-squad",
		Name:    "Exec Squad",
		Type:    SquadTypeStream,
		Domain:  "org",
		Members: []string{"ceo", "lead"},
		Scope: &ScopeRule{
			Operations: []string{"read", "write", "approve"},
			Tools:      []string{"git", "go", "deploy"},
			Networks:   []string{"internal"},
		},
		SubSquads: []Squad{
			{
				ID:      "eng-pod",
				Name:    "Eng Pod",
				Type:    SquadTypeStream,
				Domain:  "eng",
				Members: []string{"lead", "dev1"},
				Scope: &ScopeRule{
					Operations: []string{"read", "write"},
					Tools:      []string{"git", "go"},
				},
				SubSquads: []Squad{
					{
						ID:      "runtime",
						Name:    "Runtime",
						Type:    SquadTypeSubsystem,
						Domain:  "runtime",
						Members: []string{"dev2", "dev1"},
						Scope: &ScopeRule{
							Operations: []string{"read"},
						},
					},
				},
			},
		},
	}
	if err := mgr.Create(root); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Top-level resolves direct + nested inline sub-squads deduplicated in order.
	resRoot, err := mgr.Resolve("exec-squad")
	if err != nil {
		t.Fatalf("Resolve(exec-squad): %v", err)
	}
	if resRoot.CanonicalID != "exec-squad" {
		t.Errorf("CanonicalID = %q, want exec-squad", resRoot.CanonicalID)
	}
	if len(resRoot.Ancestors) != 0 {
		t.Errorf("root ancestors = %d, want 0", len(resRoot.Ancestors))
	}
	wantRootMembers := []string{"ceo", "lead", "dev1", "dev2"}
	if !reflect.DeepEqual(resRoot.EffectiveMembers, wantRootMembers) {
		t.Errorf("root EffectiveMembers = %v, want %v", resRoot.EffectiveMembers, wantRootMembers)
	}

	// Deep nested sub-squad path resolves members and least-privilege intersected scope.
	resRuntime, err := mgr.Resolve("exec-squad/eng-pod/runtime")
	if err != nil {
		t.Fatalf("Resolve(exec-squad/eng-pod/runtime): %v", err)
	}
	if resRuntime.CanonicalID != "exec-squad/eng-pod/runtime" {
		t.Errorf("CanonicalID = %q", resRuntime.CanonicalID)
	}
	if len(resRuntime.Ancestors) != 2 || resRuntime.Ancestors[0].ID != "exec-squad" || resRuntime.Ancestors[1].ID != "eng-pod" {
		t.Errorf("Ancestors = %+v", resRuntime.Ancestors)
	}
	wantRuntimeMembers := []string{"dev2", "dev1"}
	if !reflect.DeepEqual(resRuntime.EffectiveMembers, wantRuntimeMembers) {
		t.Errorf("runtime EffectiveMembers = %v, want %v", resRuntime.EffectiveMembers, wantRuntimeMembers)
	}
	if resRuntime.EffectiveScope == nil {
		t.Fatal("expected non-nil EffectiveScope")
	}
	if !reflect.DeepEqual(resRuntime.EffectiveScope.Operations, []string{"read"}) {
		t.Errorf("EffectiveScope.Operations = %v, want [read]", resRuntime.EffectiveScope.Operations)
	}
	if !reflect.DeepEqual(resRuntime.EffectiveScope.Tools, []string{"git", "go"}) {
		t.Errorf("EffectiveScope.Tools = %v, want [git go]", resRuntime.EffectiveScope.Tools)
	}
	if !reflect.DeepEqual(resRuntime.EffectiveScope.Networks, []string{"internal"}) {
		t.Errorf("EffectiveScope.Networks = %v, want [internal]", resRuntime.EffectiveScope.Networks)
	}

	// Lookup returns target and ancestors without mutating internal state.
	sub, anc, err := mgr.Lookup("exec-squad/eng-pod")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if sub.ID != "eng-pod" || len(anc) != 1 || anc[0].ID != "exec-squad" {
		t.Fatalf("Lookup returned sub=%q anc=%+v", sub.ID, anc)
	}
	sub.Members[0] = "mutated"
	sub2, _, _ := mgr.Lookup("exec-squad/eng-pod")
	if sub2.Members[0] == "mutated" {
		t.Fatal("Lookup did not deep-clone sub-squad members")
	}
}

func TestResolve_SquadRefsSelectorsAndLocalShorthand(t *testing.T) {
	mgr := NewManager()
	if err := mgr.Create(Squad{
		ID: "eng", Name: "Eng", Type: SquadTypeStream, Domain: "eng",
		Members: []string{"alice", "bob", "carol"},
		SubSquads: []Squad{
			{ID: "qa", Name: "QA", Type: SquadTypeEnabling, Domain: "qa", Members: []string{"dana", "erin"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Create(Squad{
		ID: "review", Name: "Review", Type: SquadTypeStream, Domain: "review",
		Members: []string{"zoe"},
		SquadRefs: []SquadRef{
			{Squad: "eng", Include: []string{"carol", "alice"}},
			{Squad: "eng/qa", Exclude: []string{"erin", "absent-member"}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	res, err := mgr.Resolve("review")
	if err != nil {
		t.Fatalf("Resolve(review): %v", err)
	}
	want := []string{"zoe", "carol", "alice", "dana"}
	if !reflect.DeepEqual(res.EffectiveMembers, want) {
		t.Errorf("EffectiveMembers = %v, want %v", res.EffectiveMembers, want)
	}

	// Include + Exclude together.
	if err := mgr.Create(Squad{
		ID: "subset", Name: "Subset", Type: SquadTypeStream, Domain: "sub",
		SquadRefs: []SquadRef{
			{Squad: "eng", Include: []string{"carol", "bob", "alice"}, Exclude: []string{"bob"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := mgr.ResolveEffectiveMembers("subset")
	if err != nil {
		t.Fatalf("ResolveEffectiveMembers(subset): %v", err)
	}
	if !reflect.DeepEqual(got, []string{"carol", "alice"}) {
		t.Errorf("subset EffectiveMembers = %v, want [carol alice]", got)
	}

	// Include fails closed when profile is not an effective member of target.
	if err := mgr.Create(Squad{
		ID: "bad-include", Name: "Bad", Type: SquadTypeStream, Domain: "d",
		SquadRefs: []SquadRef{{Squad: "eng", Include: []string{"alice", "ghost"}}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Resolve("bad-include"); err == nil || !strings.Contains(err.Error(), `included profile "ghost" is not an effective member of "eng"`) {
		t.Fatalf("expected fail-closed include error, got %v", err)
	}

	// Local inline shorthand when ref.Squad has no '/' and no top-level squad matches.
	if err := mgr.Create(Squad{
		ID: "local-parent", Name: "Local Parent", Type: SquadTypeStream, Domain: "d",
		SubSquads: []Squad{
			{ID: "inner-pod", Name: "Inner Pod", Type: SquadTypeStream, Domain: "d", Members: []string{"p1", "p2"}},
		},
		SquadRefs: []SquadRef{
			{Squad: "inner-pod", Exclude: []string{"p2"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	gotLocal, err := mgr.ResolveEffectiveMembers("local-parent")
	if err != nil {
		t.Fatalf("ResolveEffectiveMembers(local-parent): %v", err)
	}
	if !reflect.DeepEqual(gotLocal, []string{"p1", "p2"}) {
		t.Errorf("local-parent EffectiveMembers = %v, want [p1 p2]", gotLocal)
	}
}

func TestResolve_DiamondDAGAndCycleDetection(t *testing.T) {
	t.Run("diamond DAG succeeds and deduplicates", func(t *testing.T) {
		mgr := NewManager()
		for _, s := range []Squad{
			{ID: "d", Name: "D", Type: SquadTypePlatform, Domain: "d", Members: []string{"shared", "d-only"}},
			{ID: "b", Name: "B", Type: SquadTypeStream, Domain: "b", Members: []string{"b-only"}, SquadRefs: []SquadRef{{Squad: "d"}}},
			{ID: "c", Name: "C", Type: SquadTypeStream, Domain: "c", Members: []string{"c-only"}, SquadRefs: []SquadRef{{Squad: "d"}}},
			{ID: "a", Name: "A", Type: SquadTypeStream, Domain: "a", Members: []string{"a-only"}, SquadRefs: []SquadRef{{Squad: "b"}, {Squad: "c"}}},
		} {
			if err := mgr.Create(s); err != nil {
				t.Fatal(err)
			}
		}
		got, err := mgr.ResolveEffectiveMembers("a")
		if err != nil {
			t.Fatalf("diamond DAG failed: %v", err)
		}
		want := []string{"a-only", "b-only", "shared", "d-only", "c-only"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("diamond EffectiveMembers = %v, want %v", got, want)
		}
	})

	t.Run("self cycle returns CycleError", func(t *testing.T) {
		mgr := NewManager()
		_ = mgr.Create(Squad{ID: "a", Name: "A", Type: SquadTypeStream, Domain: "d", SquadRefs: []SquadRef{{Squad: "a"}}})
		_, err := mgr.Resolve("a")
		var cycleErr *CycleError
		if !errors.As(err, &cycleErr) {
			t.Fatalf("expected *CycleError, got %T: %v", err, err)
		}
		if !strings.Contains(cycleErr.Error(), "a -> a") {
			t.Errorf("CycleError = %q, want a -> a", cycleErr.Error())
		}
	})

	t.Run("mutual cycle returns CycleError", func(t *testing.T) {
		mgr := NewManager()
		_ = mgr.Create(Squad{ID: "a", Name: "A", Type: SquadTypeStream, Domain: "d", SquadRefs: []SquadRef{{Squad: "b"}}})
		_ = mgr.Create(Squad{ID: "b", Name: "B", Type: SquadTypeStream, Domain: "d", SquadRefs: []SquadRef{{Squad: "a"}}})
		_, err := mgr.Resolve("a")
		var cycleErr *CycleError
		if !errors.As(err, &cycleErr) {
			t.Fatalf("expected *CycleError, got %T: %v", err, err)
		}
		if !strings.Contains(cycleErr.Error(), "a -> b -> a") {
			t.Errorf("CycleError = %q, want a -> b -> a", cycleErr.Error())
		}
	})

	t.Run("inline sub-squad referencing ancestor returns CycleError", func(t *testing.T) {
		mgr := NewManager()
		_ = mgr.Create(Squad{
			ID: "a", Name: "A", Type: SquadTypeStream, Domain: "d",
			SubSquads: []Squad{
				{ID: "sub", Name: "Sub", Type: SquadTypeStream, Domain: "d", SquadRefs: []SquadRef{{Squad: "a"}}},
			},
		})
		for _, target := range []string{"a", "a/sub"} {
			_, err := mgr.Resolve(target)
			var cycleErr *CycleError
			if !errors.As(err, &cycleErr) {
				t.Fatalf("Resolve(%q): expected *CycleError, got %T: %v", target, err, err)
			}
		}
	})
}

func TestManager_IsMemberAndGetSquadsForProfile_Effective(t *testing.T) {
	mgr := NewManager()
	_ = mgr.Create(Squad{ID: "eng", Name: "Eng", Type: SquadTypeStream, Domain: "eng", Members: []string{"alice", "bob"}})
	_ = mgr.Create(Squad{
		ID: "exec", Name: "Exec", Type: SquadTypeStream, Domain: "org",
		Members: []string{"ceo"},
		SubSquads: []Squad{
			{ID: "pod", Name: "Pod", Type: SquadTypeStream, Domain: "p", Members: []string{"carol"}},
		},
		SquadRefs: []SquadRef{{Squad: "eng", Include: []string{"alice"}}},
	})
	// Broken unrelated squad should not break GetSquadsForProfile for direct members.
	_ = mgr.Create(Squad{
		ID: "broken", Name: "Broken", Type: SquadTypeStream, Domain: "d",
		Members:   []string{"alice"},
		SquadRefs: []SquadRef{{Squad: "missing-target"}},
	})

	if !mgr.IsMember("exec", "alice") || !mgr.IsMember("exec", "carol") || mgr.IsMember("exec", "bob") {
		t.Errorf("IsMember(exec): alice=%v carol=%v bob=%v",
			mgr.IsMember("exec", "alice"), mgr.IsMember("exec", "carol"), mgr.IsMember("exec", "bob"))
	}
	if !mgr.IsMember("exec/pod", "carol") || mgr.IsMember("exec/pod", "ceo") {
		t.Errorf("IsMember(exec/pod): carol=%v ceo=%v",
			mgr.IsMember("exec/pod", "carol"), mgr.IsMember("exec/pod", "ceo"))
	}

	squads := mgr.GetSquadsForProfile("alice")
	ids := make([]string, len(squads))
	for i, s := range squads {
		ids[i] = s.ID
	}
	want := []string{"broken", "eng", "exec"}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("GetSquadsForProfile(alice) = %v, want %v", ids, want)
	}
}

func TestBuildExportBundle_ComposedSquadEffectiveMembers(t *testing.T) {
	t.Setenv("APS_DATA_PATH", t.TempDir())
	for _, id := range []string{"alice", "bob", "carol"} {
		if err := core.CreateProfile(id, core.Profile{ID: id, DisplayName: id}); err != nil {
			t.Fatalf("create profile %s: %v", id, err)
		}
	}
	mgr := NewDefaultManager()
	if err := mgr.Create(Squad{ID: "base", Name: "Base", Type: SquadTypeStream, Domain: "d", Members: []string{"bob", "carol"}}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Create(Squad{
		ID: "parent", Name: "Parent", Type: SquadTypeStream, Domain: "d",
		Members: []string{"alice"},
		SubSquads: []Squad{
			{ID: "child", Name: "Child", Type: SquadTypeStream, Domain: "d", Members: []string{"bob"}},
		},
		SquadRefs: []SquadRef{{Squad: "base", Exclude: []string{"bob"}}},
	}); err != nil {
		t.Fatal(err)
	}

	bundle, err := BuildExportBundle(mgr, "parent")
	if err != nil {
		t.Fatalf("BuildExportBundle: %v", err)
	}
	gotIDs := make([]string, len(bundle.Profiles))
	for i, p := range bundle.Profiles {
		gotIDs[i] = p.ID
	}
	if !reflect.DeepEqual(gotIDs, []string{"alice", "bob", "carol"}) {
		t.Errorf("bundle profiles = %v, want [alice bob carol]", gotIDs)
	}
	if len(bundle.Squad.SubSquads) != 1 || len(bundle.Squad.SquadRefs) != 1 {
		t.Errorf("bundle lost SubSquads/SquadRefs: %+v", bundle.Squad)
	}

	// ValidateExportBundle rejects invalid inline sub-squads and blank refs.
	badBundle := &ExportBundle{
		Squad: Squad{
			ID:     "good",
			Name:   "Good",
			Type:   SquadTypeStream,
			Domain: "d",
			SubSquads: []Squad{
				{ID: "bad/sub", Name: "Bad", Type: SquadTypeStream, Domain: "d"},
			},
		},
	}
	if err := ValidateExportBundle(badBundle); err == nil {
		t.Fatal("expected ValidateExportBundle to reject invalid sub-squad ID")
	}
}
