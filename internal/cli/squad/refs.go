package squad

import (
	"fmt"
	"slices"
	"strings"

	coresquad "hop.top/aps/internal/core/squad"
)

const (
	flagCreateRef     = "ref"
	flagEditAddRef    = "add-ref"
	flagEditRemoveRef = "remove-ref"
	flagEditClearRefs = "clear-refs"
)

// parseSquadRefSpec parses a CLI squad reference spec of the form:
// <squad-id-or-path>[:include=p1,p2][:exclude=p3,p4]
// Include and exclude clauses may appear in either order.
func parseSquadRefSpec(raw string) (coresquad.SquadRef, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return coresquad.SquadRef{}, usageError(
			"squad reference spec cannot be empty",
			"use <squad-id-or-path>[:include=p1,p2][:exclude=p3,p4]",
		)
	}

	parts := strings.Split(trimmed, ":")
	target := strings.TrimSpace(parts[0])
	if target == "" || hasEmptyPathSegment(target) {
		return coresquad.SquadRef{}, usageError(
			fmt.Sprintf("invalid squad reference target in %q", raw),
			"use <squad-id-or-path>[:include=p1,p2][:exclude=p3,p4]",
		)
	}

	ref := coresquad.SquadRef{Squad: target}
	seenInclude := false
	seenExclude := false

	for _, rawClause := range parts[1:] {
		clause := strings.TrimSpace(rawClause)
		key, val, ok := strings.Cut(clause, "=")
		if !ok {
			return coresquad.SquadRef{}, usageError(
				fmt.Sprintf("invalid ref clause %q in %q: expected include=... or exclude=...", clause, raw),
				"use <squad-id-or-path>[:include=p1,p2][:exclude=p3,p4]",
			)
		}
		key = strings.TrimSpace(key)
		switch key {
		case "include":
			if seenInclude {
				return coresquad.SquadRef{}, usageError(
					fmt.Sprintf("duplicate include clause in %q", raw),
					"combine profile IDs in one include clause, e.g. :include=p1,p2",
				)
			}
			ids, err := parseSelectorList(key, val, raw)
			if err != nil {
				return coresquad.SquadRef{}, err
			}
			ref.Include = ids
			seenInclude = true
		case "exclude":
			if seenExclude {
				return coresquad.SquadRef{}, usageError(
					fmt.Sprintf("duplicate exclude clause in %q", raw),
					"combine profile IDs in one exclude clause, e.g. :exclude=p1,p2",
				)
			}
			ids, err := parseSelectorList(key, val, raw)
			if err != nil {
				return coresquad.SquadRef{}, err
			}
			ref.Exclude = ids
			seenExclude = true
		default:
			return coresquad.SquadRef{}, usageError(
				fmt.Sprintf("unknown ref modifier %q in %q: expected include or exclude", key, raw),
				"use :include=p1,p2 and/or :exclude=p3,p4",
			)
		}
	}

	return ref, nil
}

func hasEmptyPathSegment(path string) bool {
	for _, seg := range strings.Split(path, "/") {
		if strings.TrimSpace(seg) == "" {
			return true
		}
	}
	return false
}

func parseSelectorList(modifier, rawVal, fullSpec string) ([]string, error) {
	if strings.TrimSpace(rawVal) == "" {
		return nil, usageError(
			fmt.Sprintf("empty %s list in %q", modifier, fullSpec),
			fmt.Sprintf("provide comma-separated profile IDs after %s=", modifier),
		)
	}
	rawItems := strings.Split(rawVal, ",")
	ids := make([]string, 0, len(rawItems))
	for _, item := range rawItems {
		id := strings.TrimSpace(item)
		if id == "" {
			return nil, usageError(
				fmt.Sprintf("empty profile ID in %s clause of %q", modifier, fullSpec),
				fmt.Sprintf("remove empty entries from %s=...", modifier),
			)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func parseSquadRefSpecs(raws []string) ([]coresquad.SquadRef, error) {
	if len(raws) == 0 {
		return nil, nil
	}
	refs := make([]coresquad.SquadRef, 0, len(raws))
	for _, raw := range raws {
		ref, err := parseSquadRefSpec(raw)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

func applyRefEdits(existing []coresquad.SquadRef, clearRefs bool, removeRefs, addSpecs []string) ([]coresquad.SquadRef, error) {
	removes := make(map[string]struct{}, len(removeRefs))
	for _, raw := range removeRefs {
		target := strings.TrimSpace(raw)
		if target == "" {
			return nil, usageError(
				"empty squad ID in --remove-ref",
				"pass a squad ID or <parent>/<sub-id> path to --remove-ref",
			)
		}
		removes[target] = struct{}{}
	}

	adds, err := parseSquadRefSpecs(addSpecs)
	if err != nil {
		return nil, err
	}

	var next []coresquad.SquadRef
	if !clearRefs {
		for _, r := range existing {
			if _, drop := removes[r.Squad]; drop {
				continue
			}
			next = append(next, coresquad.SquadRef{
				Squad:   r.Squad,
				Include: slices.Clone(r.Include),
				Exclude: slices.Clone(r.Exclude),
			})
		}
	}

	for _, add := range adds {
		replaced := false
		for i := range next {
			if next[i].Squad == add.Squad {
				next[i] = add
				replaced = true
				break
			}
		}
		if !replaced {
			next = append(next, add)
		}
	}

	if len(next) == 0 {
		return nil, nil
	}
	return next, nil
}

func formatSquadRefSpec(ref coresquad.SquadRef) string {
	var b strings.Builder
	b.WriteString(ref.Squad)
	if len(ref.Include) > 0 {
		b.WriteString(":include=")
		b.WriteString(strings.Join(ref.Include, ","))
	}
	if len(ref.Exclude) > 0 {
		b.WriteString(":exclude=")
		b.WriteString(strings.Join(ref.Exclude, ","))
	}
	return b.String()
}

func formatSquadRefs(refs []coresquad.SquadRef) string {
	parts := make([]string, len(refs))
	for i, r := range refs {
		parts[i] = formatSquadRefSpec(r)
	}
	return strings.Join(parts, ", ")
}
