// Package dryruntest holds the assertion helpers for --dry-run tests.
package dryruntest

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Snapshot returns a stable digest of every file, directory and symlink
// under each root: path, mode, size and content hash. Two snapshots are
// equal exactly when nothing under the roots was created, removed or
// rewritten in between.
func Snapshot(t testing.TB, roots ...string) string {
	t.Helper()
	var lines []string
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
			if err != nil {
				return nil //nolint:nilerr // an unreadable path is skipped, not fatal
			}
			info, ierr := os.Lstat(p)
			if ierr != nil {
				return nil //nolint:nilerr // a path that vanished mid-walk is skipped
			}
			line := p + " " + info.Mode().String()
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				dest, _ := os.Readlink(p)
				line += " -> " + dest
			case info.Mode().IsRegular():
				b, _ := os.ReadFile(p) //nolint:gosec // the path comes from the walk of a test directory
				sum := sha256.Sum256(b)
				line += " " + hex.EncodeToString(sum[:8])
			}
			lines = append(lines, line)
			return nil
		})
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// Equal fails the test when the roots changed between before and now.
func Equal(t testing.TB, before string, roots ...string) {
	t.Helper()
	if after := Snapshot(t, roots...); after != before {
		t.Errorf("--dry-run wrote to disk\nbefore:\n%s\nafter:\n%s", before, after)
	}
}
