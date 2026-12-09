package capability

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hop.top/aps/internal/cli/exit"
	"hop.top/aps/internal/core/capability"
	"hop.top/kit/go/runtime/domain"
)

// A delete held back by active links removed nothing, so it must not
// report success: conflict class (exit 4), empty stdout, capability and
// its link intact. --force then deletes.
func TestDeleteWithActiveLinksFailsWithoutForce(t *testing.T) {
	for _, format := range []string{"", "json", "yaml"} {
		t.Run("format="+format, func(t *testing.T) {
			isolateStore(t)
			src := filepath.Join(t.TempDir(), "dotfile")
			if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := runCap(t, "", "adopt", src, "--name", "adopted"); err != nil {
				t.Fatalf("adopt: %v", err)
			}

			out, errOut, err := runCap(t, format, "delete", "adopted")
			if err == nil {
				t.Fatal("delete of a linked capability without --force exited 0")
			}
			if !errors.Is(err, domain.ErrConflict) {
				t.Errorf("err = %v, want conflict class", err)
			}
			if got := exit.Code(exit.Envelope(err)); got != 4 {
				t.Errorf("exit code = %d, want 4", got)
			}
			if out != "" {
				t.Errorf("stdout must stay empty on failure, got %q", out)
			}
			if strings.Contains(errOut, "Deleted") {
				t.Errorf("a refused delete must not print a success line, got %q", errOut)
			}
			if _, err := capability.LoadCapability("adopted"); err != nil {
				t.Errorf("capability must survive a refused delete: %v", err)
			}
			if _, err := os.Lstat(src); err != nil {
				t.Errorf("adopted link must survive a refused delete: %v", err)
			}

			if _, _, err := runCap(t, format, "delete", "adopted", "--force"); err != nil {
				t.Fatalf("delete --force: %v", err)
			}
			if _, err := capability.LoadCapability("adopted"); err == nil {
				t.Error("capability still present after delete --force")
			}
		})
	}
}
