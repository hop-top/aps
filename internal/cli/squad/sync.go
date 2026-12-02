package squad

import (
	"hop.top/aps/internal/core"
)

// syncProfileSquad mirrors squad membership onto a local profile's Squads
// slice when that profile exists on disk. Missing profiles and non-local
// member IDs are silently skipped so squads retain their verbatim member-ID
// contract.
func syncProfileSquad(profileID, squadID string, add bool) {
	if err := core.ValidateProfileID(profileID); err != nil {
		return
	}
	p, err := core.LoadProfile(profileID)
	if err != nil {
		return
	}

	if add {
		if p.IsMemberOfSquad(squadID) {
			return
		}
		p.AddSquad(squadID)
	} else {
		if !p.IsMemberOfSquad(squadID) {
			return
		}
		p.RemoveSquad(squadID)
	}
	_ = core.SaveProfile(p)
}
