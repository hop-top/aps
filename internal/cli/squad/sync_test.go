package squad

import (
	"os"
	"path/filepath"
	"testing"

	"hop.top/aps/internal/core"
)

func createLocalProfile(t *testing.T, id string, squads ...string) {
	t.Helper()
	p := core.Profile{
		ID:          id,
		DisplayName: id,
		Squads:      squads,
	}
	if err := core.CreateProfile(id, p); err != nil {
		t.Fatalf("create profile %q: %v", id, err)
	}
}

func assertProfileSquad(t *testing.T, profileID, squadID string, want bool) {
	t.Helper()
	p, err := core.LoadProfile(profileID)
	if err != nil {
		t.Fatalf("load profile %q: %v", profileID, err)
	}
	if got := p.IsMemberOfSquad(squadID); got != want {
		t.Errorf("profile %q membership in %q = %v, want %v (squads=%v)", profileID, squadID, got, want, p.Squads)
	}
}

func TestSquadSync_CreateAndMembersAddRemove(t *testing.T) {
	useDataDir(t)
	createLocalProfile(t, "alice")
	createLocalProfile(t, "bob")

	mustRun(t, "create", "Core Team", "--type", "stream-aligned", "--domain", "core", "--members", "alice,ghost")
	assertProfileSquad(t, "alice", "core-team", true)
	assertProfileSquad(t, "bob", "core-team", false)

	mustRun(t, "members", "add", "core-team", "bob")
	mustRun(t, "members", "add", "core-team", "ghost-two")
	assertProfileSquad(t, "bob", "core-team", true)

	mustRun(t, "members", "remove", "core-team", "alice")
	mustRun(t, "members", "remove", "core-team", "ghost")
	assertProfileSquad(t, "alice", "core-team", false)
	assertProfileSquad(t, "bob", "core-team", true)
}

func TestSquadSync_DeleteCleansLocalProfiles(t *testing.T) {
	useDataDir(t)
	createLocalProfile(t, "alice")
	createLocalProfile(t, "bob")

	mustRun(t, "create", "Ops", "--type", "platform", "--domain", "infra", "--members", "alice,bob,ghost")
	mustRun(t, "create", "Other", "--type", "enabling", "--domain", "tooling", "--members", "alice")

	assertProfileSquad(t, "alice", "ops", true)
	assertProfileSquad(t, "alice", "other", true)
	assertProfileSquad(t, "bob", "ops", true)

	mustRun(t, "delete", "ops")

	assertProfileSquad(t, "alice", "ops", false)
	assertProfileSquad(t, "alice", "other", true)
	assertProfileSquad(t, "bob", "ops", false)
}

func TestSquadSync_UnknownAndUnsafeMemberIDsSucceed(t *testing.T) {
	useDataDir(t)

	mustRun(t, "create", "Verbatim", "--type", "enabling", "--domain", "ext", "--members", "remote-agent,../escape")
	mustRun(t, "members", "add", "verbatim", "another-unknown")
	mustRun(t, "members", "remove", "verbatim", "another-unknown")
	mustRun(t, "delete", "verbatim")

	dataDir, err := core.GetDataDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "escape")); !os.IsNotExist(err) {
		t.Errorf("unsafe member ID created path outside profiles: %v", err)
	}
}

func TestSquadSync_DeleteFailureLeavesProfilesUntouched(t *testing.T) {
	useDataDir(t)
	createLocalProfile(t, "alice", "missing-squad")

	if _, _, err := runSquad(t, "delete", "missing-squad"); err == nil {
		t.Fatal("expected delete of missing squad to fail")
	}
	assertProfileSquad(t, "alice", "missing-squad", true)
}
