package squad

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// CycleError reports a cycle detected while resolving squad references.
type CycleError struct {
	Path []string
}

// Error formats the cycle path as "squad reference cycle: a -> b -> a".
func (e *CycleError) Error() string {
	return "squad reference cycle: " + strings.Join(e.Path, " -> ")
}

// ResolvedSquad holds a looked-up squad together with its canonical path,
// inline ancestor chain, deduplicated effective member profile IDs, and
// effective intersected scope.
type ResolvedSquad struct {
	Squad            Squad
	CanonicalID      string
	Ancestors        []Squad
	EffectiveMembers []string
	EffectiveScope   *ScopeRule
}

// Lookup finds a top-level squad ("<id>") or inline sub-squad ("<parent>/<sub-id>")
// and returns a cloned copy of the target along with its cloned ancestor chain
// (nil for top-level squads).
func (m *Manager) Lookup(idOrPath string) (*Squad, []Squad, error) {
	unlock, err := m.lock()
	if err != nil {
		return nil, nil, err
	}
	defer unlock()

	target, ancestors, err := lookupInMap(m.squads, m.broken, idOrPath)
	if err != nil {
		return nil, nil, err
	}

	cp := cloneSquad(target)
	var ancCopy []Squad
	if len(ancestors) > 0 {
		ancCopy = make([]Squad, len(ancestors))
		for i := range ancestors {
			ancCopy[i] = cloneSquad(&ancestors[i])
		}
	}
	return &cp, ancCopy, nil
}

// Resolve resolves a top-level squad or inline sub-squad path into its
// effective deduplicated member list and intersected ancestor scope.
func (m *Manager) Resolve(idOrPath string) (*ResolvedSquad, error) {
	unlock, err := m.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()

	return resolveInMap(m.squads, m.broken, idOrPath)
}

// ResolveEffectiveMembers resolves and returns the deduplicated effective
// member profile IDs for a top-level squad or inline sub-squad path.
func (m *Manager) ResolveEffectiveMembers(idOrPath string) ([]string, error) {
	res, err := m.Resolve(idOrPath)
	if err != nil {
		return nil, err
	}
	return res.EffectiveMembers, nil
}

// ResolveCandidate validates and resolves a candidate squad overlay against
// the current store without mutating stored state.
func (m *Manager) ResolveCandidate(s Squad) (*ResolvedSquad, error) {
	unlock, err := m.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()

	overlay := maps.Clone(m.squads)
	if overlay == nil {
		overlay = make(map[string]*Squad, 1)
	}
	cp := cloneSquad(&s)
	overlay[s.ID] = &cp

	brokenOverlay := maps.Clone(m.broken)
	delete(brokenOverlay, s.ID)

	return resolveInMap(overlay, brokenOverlay, s.ID)
}

func lookupInMap(squads map[string]*Squad, broken map[string]error, idOrPath string) (*Squad, []Squad, error) {
	if idOrPath == "" {
		return nil, nil, fmt.Errorf("squad not found: %s", idOrPath)
	}
	parts := strings.Split(idOrPath, "/")
	for _, seg := range parts {
		if seg == "" {
			return nil, nil, fmt.Errorf("squad not found: %s", idOrPath)
		}
	}

	root, ok := squads[parts[0]]
	if !ok {
		if err, bad := broken[parts[0]]; bad {
			return nil, nil, err
		}
		return nil, nil, fmt.Errorf("squad not found: %s", idOrPath)
	}
	if len(parts) == 1 {
		return root, nil, nil
	}

	ancestors := make([]Squad, 0, len(parts)-1)
	cur := root
	for _, seg := range parts[1:] {
		ancestors = append(ancestors, *cur)
		var next *Squad
		for i := range cur.SubSquads {
			if cur.SubSquads[i].ID == seg {
				next = &cur.SubSquads[i]
				break
			}
		}
		if next == nil {
			return nil, nil, fmt.Errorf("squad not found: %s", idOrPath)
		}
		cur = next
	}
	return cur, ancestors, nil
}

func resolveInMap(squads map[string]*Squad, broken map[string]error, idOrPath string) (*ResolvedSquad, error) {
	target, ancestors, err := lookupInMap(squads, broken, idOrPath)
	if err != nil {
		return nil, err
	}

	members, err := resolveMembers(squads, broken, idOrPath, target, nil, make(map[string]bool))
	if err != nil {
		return nil, err
	}

	var ancCopy []Squad
	if len(ancestors) > 0 {
		ancCopy = make([]Squad, len(ancestors))
		for i := range ancestors {
			ancCopy[i] = cloneSquad(&ancestors[i])
		}
	}

	return &ResolvedSquad{
		Squad:            cloneSquad(target),
		CanonicalID:      idOrPath,
		Ancestors:        ancCopy,
		EffectiveMembers: members,
		EffectiveScope:   computeEffectiveScope(ancestors, target),
	}, nil
}

func resolveMembers(
	squads map[string]*Squad,
	broken map[string]error,
	canonicalID string,
	target *Squad,
	stack []string,
	inStack map[string]bool,
) ([]string, error) {
	if inStack[canonicalID] {
		start := slices.Index(stack, canonicalID)
		if start < 0 {
			start = 0
		}
		path := make([]string, 0, len(stack)-start+1)
		path = append(path, stack[start:]...)
		path = append(path, canonicalID)
		return nil, &CycleError{Path: path}
	}

	nextStack := append(stack, canonicalID)
	inStack[canonicalID] = true
	defer delete(inStack, canonicalID)

	raw := make([]string, 0, len(target.Members))
	raw = append(raw, target.Members...)

	seenSubs := make(map[string]struct{}, len(target.SubSquads))
	for i := range target.SubSquads {
		sub := &target.SubSquads[i]
		if err := validStorageID(sub.ID); err != nil {
			return nil, fmt.Errorf("squad %q: sub-squad %q: %w", canonicalID, sub.ID, err)
		}
		if _, dup := seenSubs[sub.ID]; dup {
			return nil, fmt.Errorf("squad %q: duplicate sub-squad ID %q", canonicalID, sub.ID)
		}
		seenSubs[sub.ID] = struct{}{}

		subPath := canonicalID + "/" + sub.ID
		subMembers, err := resolveMembers(squads, broken, subPath, sub, nextStack, inStack)
		if err != nil {
			return nil, err
		}
		raw = append(raw, subMembers...)
	}

	for i, ref := range target.SquadRefs {
		refSquad := strings.TrimSpace(ref.Squad)
		if refSquad == "" {
			return nil, fmt.Errorf("squad %q: squad ref at index %d: target squad is required", canonicalID, i)
		}
		refCanonicalID, refTarget, err := resolveRefTarget(squads, broken, canonicalID, refSquad)
		if err != nil {
			return nil, fmt.Errorf("squad %q: ref %q: %w", canonicalID, ref.Squad, err)
		}
		refMembers, err := resolveMembers(squads, broken, refCanonicalID, refTarget, nextStack, inStack)
		if err != nil {
			return nil, err
		}
		selected, err := applySelectors(ref.Squad, refMembers, ref.Include, ref.Exclude)
		if err != nil {
			return nil, err
		}
		raw = append(raw, selected...)
	}

	return dedupeMembers(raw), nil
}

func resolveRefTarget(
	squads map[string]*Squad,
	broken map[string]error,
	parentCanonicalID string,
	refSquad string,
) (string, *Squad, error) {
	target, _, err := lookupInMap(squads, broken, refSquad)
	if err == nil {
		return refSquad, target, nil
	}
	if !strings.Contains(refSquad, "/") {
		if _, isBroken := broken[refSquad]; !isBroken {
			localPath := parentCanonicalID + "/" + refSquad
			if localTarget, _, localErr := lookupInMap(squads, broken, localPath); localErr == nil {
				return localPath, localTarget, nil
			}
		}
	}
	return "", nil, err
}

func applySelectors(refSquad string, targetMembers, include, exclude []string) ([]string, error) {
	var selected []string
	if len(include) > 0 {
		memberSet := make(map[string]struct{}, len(targetMembers))
		for _, m := range targetMembers {
			memberSet[m] = struct{}{}
		}
		selected = make([]string, 0, len(include))
		for _, rawID := range include {
			id := strings.TrimSpace(rawID)
			if id == "" {
				return nil, fmt.Errorf("squad ref %q: include entry cannot be empty", refSquad)
			}
			if _, ok := memberSet[id]; !ok {
				return nil, fmt.Errorf("squad ref %q: included profile %q is not an effective member of %q", refSquad, id, refSquad)
			}
			selected = append(selected, id)
		}
	} else {
		selected = targetMembers
	}

	if len(exclude) == 0 {
		return selected, nil
	}
	excludeSet := make(map[string]struct{}, len(exclude))
	for _, rawID := range exclude {
		id := strings.TrimSpace(rawID)
		if id == "" {
			return nil, fmt.Errorf("squad ref %q: exclude entry cannot be empty", refSquad)
		}
		excludeSet[id] = struct{}{}
	}
	filtered := make([]string, 0, len(selected))
	for _, m := range selected {
		if _, drop := excludeSet[m]; !drop {
			filtered = append(filtered, m)
		}
	}
	return filtered, nil
}

func dedupeMembers(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, id := range in {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func computeEffectiveScope(ancestors []Squad, target *Squad) *ScopeRule {
	scopes := make([]Scope, 0, len(ancestors)+1)
	for i := range ancestors {
		if ancestors[i].Scope != nil {
			scopes = append(scopes, Scope{SquadID: ancestors[i].ID, Rules: *ancestors[i].Scope})
		}
	}
	if target.Scope != nil {
		scopes = append(scopes, Scope{SquadID: target.ID, Rules: *target.Scope})
	}
	if len(scopes) == 0 {
		return nil
	}
	rule := IntersectScopes(scopes...)
	return cloneScopeRule(&rule)
}
