package squad

import (
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"
)

// Manager provides thread-safe CRUD and membership operations for squads.
// Squads are keyed by ID. A manager from NewManager is in-memory only; one
// from NewFileManager mirrors every mutation to disk and reloads before each
// operation, so separate managers (processes) over one directory agree.
type Manager struct {
	mu     sync.Mutex
	squads map[string]*Squad
	dir    string                 // empty = in-memory only
	dirFn  func() (string, error) // resolves dir per operation when set
	broken map[string]error       // squads on disk that failed to load, by dir name

	lockTimeout time.Duration // store lock wait bound; zero = default
}

// NewManager creates a Manager with an empty squad registry.
func NewManager() *Manager {
	return &Manager{
		squads: make(map[string]*Squad),
	}
}

// lock acquires the manager lock and, when file-backed, reloads state from
// disk. Callers: `unlock, err := m.lock()`.
func (m *Manager) lock() (func(), error) {
	m.mu.Lock()
	if m.dirFn != nil {
		dir, err := m.dirFn()
		if err != nil {
			m.mu.Unlock()
			return nil, err
		}
		m.dir = dir
	}
	if m.dir == "" {
		return m.mu.Unlock, nil
	}
	if err := m.reload(); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	return m.mu.Unlock, nil
}

// lockWrite is lock for mutating operations. File-backed managers also hold
// the cross-process store lock across the reload and the save, so the whole
// read-modify-write is atomic with respect to other managers and processes.
// id is validated first so a refused id leaves nothing on disk. The store
// lock is taken before the reload, so the state mutated is the
// state left by the previous holder.
func (m *Manager) lockWrite(id string) (func(), error) {
	m.mu.Lock()
	if m.dirFn != nil {
		dir, err := m.dirFn()
		if err != nil {
			m.mu.Unlock()
			return nil, err
		}
		m.dir = dir
	}
	if m.dir == "" {
		return m.mu.Unlock, nil
	}
	// An id the store would refuse must not create the lock file or dir.
	if err := validStorageID(id); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	release, err := acquireStoreLock(m.dir, m.lockTimeout)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	if err := m.reload(); err != nil {
		release()
		m.mu.Unlock()
		return nil, err
	}
	return func() {
		release()
		m.mu.Unlock()
	}, nil
}

// Create validates and stores a new squad. Returns an error if a squad with the
// same ID already exists.
func (m *Manager) Create(s Squad) error {
	if s.ID == "" {
		return fmt.Errorf("squad ID is required")
	}
	if s.Name == "" {
		return fmt.Errorf("squad name is required")
	}

	unlock, err := m.lockWrite(s.ID)
	if err != nil {
		return err
	}
	defer unlock()

	if _, exists := m.squads[s.ID]; exists {
		return fmt.Errorf("squad already exists: %s", s.ID)
	}
	if err, bad := m.broken[s.ID]; bad {
		return fmt.Errorf("squad already exists but cannot be loaded: %w", err)
	}

	now := time.Now()
	s.CreatedAt = now
	s.UpdatedAt = now
	cp := cloneSquad(&s)
	m.squads[s.ID] = &cp

	return m.save(&cp)
}

// Get returns a copy of the squad with the given ID.
func (m *Manager) Get(id string) (*Squad, error) {
	unlock, err := m.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()

	s, err := m.find(id)
	if err != nil {
		return nil, err
	}

	cp := cloneSquad(s)
	return &cp, nil
}

// List returns copies of all squads that load. Squads whose manifest is
// unreadable are skipped; use ListChecked to observe them.
func (m *Manager) List() []Squad {
	out, _ := m.ListChecked()
	return out
}

// ListChecked is List with load errors surfaced: it returns every squad
// that loaded together with an error naming each manifest that did not.
// Callers decide whether a partial result is acceptable.
func (m *Manager) ListChecked() ([]Squad, error) {
	unlock, err := m.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()

	result := make([]Squad, 0, len(m.squads))
	for _, s := range m.squads {
		result = append(result, cloneSquad(s))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })

	return result, m.brokenErr()
}

// Update validates and replaces an existing squad. Returns an error if the
// squad does not exist.
func (m *Manager) Update(s Squad) error {
	if s.ID == "" {
		return fmt.Errorf("squad ID is required")
	}
	if s.Name == "" {
		return fmt.Errorf("squad name is required")
	}

	unlock, err := m.lockWrite(s.ID)
	if err != nil {
		return err
	}
	defer unlock()

	existing, err := m.find(s.ID)
	if err != nil {
		return err
	}

	s.CreatedAt = existing.CreatedAt
	s.UpdatedAt = time.Now()
	cp := cloneSquad(&s)
	m.squads[s.ID] = &cp

	return m.save(&cp)
}

// Delete removes a squad by ID. Returns an error if the squad does not exist.
func (m *Manager) Delete(id string) error {
	unlock, err := m.lockWrite(id)
	if err != nil {
		return err
	}
	defer unlock()

	// A squad that fails to load can still be deleted: that is how a
	// damaged record is cleared.
	_, loaded := m.squads[id]
	_, broken := m.broken[id]
	if !loaded && !broken {
		return fmt.Errorf("squad not found: %s", id)
	}

	if err := m.remove(id); err != nil {
		return err
	}
	delete(m.squads, id)
	return nil
}

// AddMember adds a profile to the squad's member list. If the profile is
// already a member, this is a no-op (returns nil).
func (m *Manager) AddMember(squadID, profileID string) error {
	unlock, err := m.lockWrite(squadID)
	if err != nil {
		return err
	}
	defer unlock()

	s, err := m.find(squadID)
	if err != nil {
		return err
	}

	for _, member := range s.Members {
		if member == profileID {
			return nil
		}
	}

	s.Members = append(s.Members, profileID)
	s.UpdatedAt = time.Now()

	return m.save(s)
}

// RemoveMember removes a profile from the squad's member list. Returns an
// error if the profile is not a member.
func (m *Manager) RemoveMember(squadID, profileID string) error {
	unlock, err := m.lockWrite(squadID)
	if err != nil {
		return err
	}
	defer unlock()

	s, err := m.find(squadID)
	if err != nil {
		return err
	}

	for i, member := range s.Members {
		if member == profileID {
			s.Members = append(s.Members[:i], s.Members[i+1:]...)
			s.UpdatedAt = time.Now()
			return m.save(s)
		}
	}

	return fmt.Errorf(
		"profile %s is not a member of squad %s", profileID, squadID,
	)
}

// GetSquadsForProfile returns copies of all top-level squads where the given
// profile is an effective member, falling back to direct members if an
// unrelated broken reference prevents resolution.
func (m *Manager) GetSquadsForProfile(profileID string) []Squad {
	unlock, err := m.lock()
	if err != nil {
		return nil
	}
	defer unlock()

	ids := make([]string, 0, len(m.squads))
	for id := range m.squads {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var result []Squad
	for _, id := range ids {
		s := m.squads[id]
		members := s.Members
		if resolved, resErr := resolveInMap(m.squads, m.broken, id); resErr == nil {
			members = resolved.EffectiveMembers
		}
		if slices.Contains(members, profileID) {
			result = append(result, cloneSquad(s))
		}
	}

	return result
}

// IsMember reports whether the given profile is an effective member of the
// squad (accepting top-level IDs or canonical <parent>/<sub-id> paths),
// falling back to direct members if resolution fails due to a broken reference.
func (m *Manager) IsMember(idOrPath, profileID string) bool {
	unlock, err := m.lock()
	if err != nil {
		return false
	}
	defer unlock()

	if resolved, resErr := resolveInMap(m.squads, m.broken, idOrPath); resErr == nil {
		return slices.Contains(resolved.EffectiveMembers, profileID)
	}
	s, _, lookupErr := lookupInMap(m.squads, m.broken, idOrPath)
	if lookupErr != nil {
		return false
	}
	return slices.Contains(s.Members, profileID)
}

// GetInheritedConfig returns the configuration a member profile inherits from
// the squad. Keys: "domain", "type", "golden_path_defined".
func (m *Manager) GetInheritedConfig(squadID string) (map[string]any, error) {
	unlock, err := m.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()

	s, err := m.find(squadID)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"domain":              s.Domain,
		"type":                string(s.Type),
		"golden_path_defined": s.GoldenPathDefined,
	}, nil
}

func cloneSquad(s *Squad) Squad {
	cp := *s
	cp.Members = make([]string, len(s.Members))
	copy(cp.Members, s.Members)
	cp.SubSquads = cloneSubSquads(s.SubSquads)
	cp.SquadRefs = cloneSquadRefs(s.SquadRefs)
	cp.Scope = cloneScopeRule(s.Scope)
	cp.ExitCondition = cloneExitCondition(s.ExitCondition)
	cp.Contracts = cloneContracts(s.Contracts)
	return cp
}

func cloneSubSquads(in []Squad) []Squad {
	if in == nil {
		return nil
	}
	out := make([]Squad, len(in))
	for i := range in {
		out[i] = cloneSquad(&in[i])
	}
	return out
}

func cloneSquadRefs(in []SquadRef) []SquadRef {
	if in == nil {
		return nil
	}
	out := make([]SquadRef, len(in))
	for i, r := range in {
		out[i] = SquadRef{
			Squad:   r.Squad,
			Include: slices.Clone(r.Include),
			Exclude: slices.Clone(r.Exclude),
		}
	}
	return out
}

func cloneScopeRule(in *ScopeRule) *ScopeRule {
	if in == nil {
		return nil
	}
	return &ScopeRule{
		FilePatterns: slices.Clone(in.FilePatterns),
		Operations:   slices.Clone(in.Operations),
		Tools:        slices.Clone(in.Tools),
		Secrets:      slices.Clone(in.Secrets),
		Networks:     slices.Clone(in.Networks),
	}
}

func cloneExitCondition(in *ExitCondition) *ExitCondition {
	if in == nil {
		return nil
	}
	cp := *in
	cp.HandoffArtifacts = slices.Clone(in.HandoffArtifacts)
	if in.CompletedAt != nil {
		t := *in.CompletedAt
		cp.CompletedAt = &t
	}
	return &cp
}

func cloneContracts(in []Contract) []Contract {
	if in == nil {
		return nil
	}
	out := make([]Contract, len(in))
	for i, c := range in {
		cp := c
		cp.InputSchema = cloneMap(c.InputSchema)
		cp.OutputSchema = cloneMap(c.OutputSchema)
		if c.Timebox != nil {
			tb := *c.Timebox
			cp.Timebox = &tb
		}
		out[i] = cp
	}
	return out
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneAny(v)
	}
	return out
}

func cloneAny(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return cloneMap(val)
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = cloneAny(elem)
		}
		return out
	default:
		return val
	}
}
