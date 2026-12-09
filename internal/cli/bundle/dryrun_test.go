package bundle

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"hop.top/aps/internal/cli/dryrun/dryruntest"
)

func TestCreateAndDeleteHonourDryRun(t *testing.T) {
	isolateStore(t)
	home := os.Getenv("HOME")
	root := filepath.Dir(home)

	before := dryruntest.Snapshot(t, root)
	out, _, err := runBundle(t, "json", "create", "mine", "--dry-run")
	if err != nil {
		t.Fatalf("create --dry-run: %v", err)
	}
	var plan struct {
		Effects []struct{ Kind string } `json:"effects"`
	}
	if err := json.Unmarshal([]byte(out), &plan); err != nil || len(plan.Effects) != 1 || plan.Effects[0].Kind != "create" {
		t.Fatalf("create plan = %s (%v)", out, err)
	}
	dryruntest.Equal(t, before, root)

	if _, _, err := runBundle(t, "json", "create", "mine"); err != nil {
		t.Fatal(err)
	}
	before = dryruntest.Snapshot(t, root)
	out, _, err = runBundle(t, "json", "delete", "mine", "--dry-run")
	if err != nil {
		t.Fatalf("delete --dry-run: %v", err)
	}
	if err := json.Unmarshal([]byte(out), &plan); err != nil || len(plan.Effects) != 1 || plan.Effects[0].Kind != "delete" {
		t.Fatalf("delete plan = %s (%v)", out, err)
	}
	dryruntest.Equal(t, before, root)
}
