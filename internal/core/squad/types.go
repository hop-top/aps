package squad

import (
	"fmt"
	"strings"
	"time"
)

// SquadType represents the team topology type of a squad.
type SquadType string

const (
	SquadTypeStream    SquadType = "stream-aligned"
	SquadTypeEnabling  SquadType = "enabling"
	SquadTypeSubsystem SquadType = "complicated-subsystem"
	SquadTypePlatform  SquadType = "platform"
)

// ValidSquadTypes enumerates all valid squad types.
var ValidSquadTypes = []SquadType{SquadTypeStream, SquadTypeEnabling, SquadTypeSubsystem, SquadTypePlatform}

// Validate checks if the squad type is valid.
func (t SquadType) Validate() error {
	switch t {
	case SquadTypeStream, SquadTypeEnabling, SquadTypeSubsystem, SquadTypePlatform:
		return nil
	default:
		return fmt.Errorf("invalid squad type: %q", t)
	}
}

// InteractionMode represents how squads interact with each other.
type InteractionMode string

const (
	ModeXaaS          InteractionMode = "x-as-a-service"
	ModeCollaboration InteractionMode = "collaboration"
	ModeFacilitating  InteractionMode = "facilitating"
)

// ValidInteractionModes enumerates all valid interaction modes.
var ValidInteractionModes = []InteractionMode{ModeXaaS, ModeCollaboration, ModeFacilitating}

// Validate checks if the interaction mode is valid.
func (m InteractionMode) Validate() error {
	switch m {
	case ModeXaaS, ModeCollaboration, ModeFacilitating:
		return nil
	default:
		return fmt.Errorf("invalid interaction mode: %q", m)
	}
}

// SquadRef references an existing squad (top-level ID or canonical parent/sub path)
// and optionally projects a subset of its resolved effective member profiles.
//
//nolint:revive // name matches domain model and sibling SquadType
type SquadRef struct {
	Squad   string   `json:"squad"             yaml:"squad"`
	Include []string `json:"include,omitempty" yaml:"include,omitempty"`
	Exclude []string `json:"exclude,omitempty" yaml:"exclude,omitempty"`
}

// Squad represents a team topology squad with its members and domain.
type Squad struct {
	ID                string         `json:"id" yaml:"id"`
	Name              string         `json:"name" yaml:"name"`
	Type              SquadType      `json:"type" yaml:"type"`
	Domain            string         `json:"domain" yaml:"domain"`
	Description       string         `json:"description,omitempty" yaml:"description,omitempty"`
	Members           []string       `json:"members" yaml:"members"` // profile IDs
	SubSquads         []Squad        `json:"sub_squads,omitempty" yaml:"sub_squads,omitempty"`
	SquadRefs         []SquadRef     `json:"squad_refs,omitempty" yaml:"squad_refs,omitempty"`
	GoldenPathDefined bool           `json:"golden_path_defined,omitempty" yaml:"golden_path_defined,omitempty"`
	Scope             *ScopeRule     `json:"scope,omitempty" yaml:"scope,omitempty"`
	ExitCondition     *ExitCondition `json:"exit_condition,omitempty" yaml:"exit_condition,omitempty"`
	Contracts         []Contract     `json:"contracts,omitempty" yaml:"contracts,omitempty"`
	CreatedAt         time.Time      `json:"created_at" yaml:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at" yaml:"updated_at"`
}

// Validate checks required fields, type validity, and composition rules.
func (s *Squad) Validate() error {
	if s.ID == "" {
		return fmt.Errorf("squad ID is required")
	}
	if s.Name == "" {
		return fmt.Errorf("squad name is required")
	}
	if err := s.Type.Validate(); err != nil {
		return err
	}
	if len(s.Members) == 0 && len(s.SubSquads) == 0 && len(s.SquadRefs) == 0 {
		return fmt.Errorf("squad must have at least one member")
	}
	seenSubs := make(map[string]struct{}, len(s.SubSquads))
	for i := range s.SubSquads {
		sub := &s.SubSquads[i]
		if err := validStorageID(sub.ID); err != nil {
			return fmt.Errorf("sub-squad %q: %w", sub.ID, err)
		}
		if _, dup := seenSubs[sub.ID]; dup {
			return fmt.Errorf("duplicate sub-squad ID %q in squad %q", sub.ID, s.ID)
		}
		seenSubs[sub.ID] = struct{}{}
		if err := sub.Validate(); err != nil {
			return fmt.Errorf("sub-squad %q: %w", sub.ID, err)
		}
	}
	return validateSquadRefs(s.SquadRefs)
}

// ValidateComposition validates inline sub-squads and squad references
// recursively without requiring non-empty member lists.
func (s *Squad) ValidateComposition() error {
	seenSubs := make(map[string]struct{}, len(s.SubSquads))
	for i := range s.SubSquads {
		sub := &s.SubSquads[i]
		if err := validStorageID(sub.ID); err != nil {
			return fmt.Errorf("sub-squad %q: %w", sub.ID, err)
		}
		if _, dup := seenSubs[sub.ID]; dup {
			return fmt.Errorf("duplicate sub-squad ID %q in squad %q", sub.ID, s.ID)
		}
		seenSubs[sub.ID] = struct{}{}
		if sub.Name == "" {
			return fmt.Errorf("sub-squad %q: squad name is required", sub.ID)
		}
		if err := sub.Type.Validate(); err != nil {
			return fmt.Errorf("sub-squad %q: %w", sub.ID, err)
		}
		if err := sub.ValidateComposition(); err != nil {
			return fmt.Errorf("sub-squad %q: %w", sub.ID, err)
		}
	}
	return validateSquadRefs(s.SquadRefs)
}

func validateSquadRefs(refs []SquadRef) error {
	for i, ref := range refs {
		if strings.TrimSpace(ref.Squad) == "" {
			return fmt.Errorf("squad ref at index %d: target squad is required", i)
		}
		for _, id := range ref.Include {
			if strings.TrimSpace(id) == "" {
				return fmt.Errorf("squad ref %q: include entry cannot be empty", ref.Squad)
			}
		}
		for _, id := range ref.Exclude {
			if strings.TrimSpace(id) == "" {
				return fmt.Errorf("squad ref %q: exclude entry cannot be empty", ref.Squad)
			}
		}
	}
	return nil
}

// OwnsDomain returns true for squad types that own a domain boundary.
func (s *Squad) OwnsDomain() bool {
	return s.Type == SquadTypeStream || s.Type == SquadTypeSubsystem || s.Type == SquadTypePlatform
}

// IsTemporary returns true for squad types that are inherently temporary.
func (s *Squad) IsTemporary() bool {
	return s.Type == SquadTypeEnabling
}

// RequiresExitCondition returns true for squad types that need a defined exit condition.
func (s *Squad) RequiresExitCondition() bool {
	return s.Type == SquadTypeEnabling
}

// matchesDomain performs a case-insensitive contains check on the squad's domain.
func (s *Squad) matchesDomain(domain string) bool {
	return strings.Contains(strings.ToLower(s.Domain), strings.ToLower(domain))
}

// Topology holds a collection of squads.
type Topology struct {
	Squads []Squad `json:"squads" yaml:"squads"`
}
