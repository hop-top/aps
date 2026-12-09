package core

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateDocsToWritesProgressToLog(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "docs")
	var log bytes.Buffer
	if err := GenerateDocsTo(dest, &log); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "Generated "+filepath.Join(dest, "README.md")) {
		t.Errorf("progress log = %q", log.String())
	}

	// A nil log discards the lines.
	if err := GenerateDocsTo(filepath.Join(t.TempDir(), "d2"), nil); err != nil {
		t.Fatal(err)
	}
}
