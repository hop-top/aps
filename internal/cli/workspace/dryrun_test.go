package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"hop.top/aps/internal/cli/dryrun/dryruntest"
)

// create --dry-run validates, renders kit's plan and writes nothing.
func TestCreateDryRunWritesNothing(t *testing.T) {
	isolate(t)
	root := filepath.Dir(os.Getenv("APS_DATA_PATH"))
	before := dryruntest.Snapshot(t, root)

	out := mustWS(t, "create", "demo", "--profile", "alice", "--dry-run", "--format", "json")
	var plan struct {
		Command string `json:"command"`
		Args    map[string]any
		Effects []struct {
			Kind   string `json:"kind"`
			Target string `json:"target"`
		} `json:"effects"`
	}
	if err := json.Unmarshal([]byte(out), &plan); err != nil {
		t.Fatalf("stdout is not one plan document: %v\n%s", err, out)
	}
	if len(plan.Effects) != 1 || plan.Effects[0].Kind != "create" || plan.Effects[0].Target != "workspace:demo" {
		t.Errorf("effects = %+v, want one create of workspace:demo", plan.Effects)
	}
	dryruntest.Equal(t, before, root)

	list := mustWS(t, "list", "--format", "json")
	if list != "[]\n" && list != "null\n" {
		t.Errorf("workspace list after a dry run = %q, want empty", list)
	}
}

func TestCreateDryRunRejectsInvalidConfigLikeARealRun(t *testing.T) {
	isolate(t)
	root := filepath.Dir(os.Getenv("APS_DATA_PATH"))
	before := dryruntest.Snapshot(t, root)
	if _, _, err := runWS(t, "create", "", "--profile", "alice", "--dry-run"); err == nil {
		t.Fatal("dry-run create with no name must fail like a real run")
	}
	dryruntest.Equal(t, before, root)
}
