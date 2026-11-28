package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestOnlyServeStartsReceivers pins that `aps serve` is the one place that
// starts receivers of services that take events without a webhook: no other
// command, and no extension's own Init or Start, calls it. Like
// job pollers, a receiver in every process would run twice wherever two
// aps commands overlap.
func TestOnlyServeStartsReceivers(t *testing.T) {
	root := filepath.Join("..")
	var callers []string
	require.NoError(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path) // #nosec G304 -- walks this repo's own sources
		if err != nil {
			return err
		}
		if strings.Contains(string(src), ".StartReceivers(") {
			callers = append(callers, filepath.ToSlash(path))
		}
		return nil
	}))
	// manager.go fans the call out to extensions; serve.go is its one caller.
	assert.ElementsMatch(t, []string{"../adapters/manager.go", "../cli/serve.go"}, callers)
}
