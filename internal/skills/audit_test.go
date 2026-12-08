package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewAuditLogger_DefaultPath(t *testing.T) {
	xdgDir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", xdgDir)

	logger, err := NewAuditLogger("")
	require.NoError(t, err)
	require.NotNil(t, logger)

	wantPath := filepath.Join(xdgDir, "aps", "skills", "audit.jsonl")
	assert.Equal(t, wantPath, logger.logFile)

	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(filepath.Dir(wantPath))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())
	}

	require.NoError(t, logger.Record(AuditEvent{
		EventType:      "skill_exec_allowed",
		SkillName:      "demo",
		ScriptName:     "run.sh",
		ProfileID:      "dev",
		IsolationLevel: "process",
	}))

	if runtime.GOOS != "windows" {
		fileInfo, err := os.Stat(wantPath)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), fileInfo.Mode().Perm())
	}
}

func TestAuditLogger_RecordAndRoundTrip(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "nested", "audit.jsonl")
	logger, err := NewAuditLogger(logPath)
	require.NoError(t, err)

	fixedTime := time.Date(2026, 6, 15, 12, 30, 0, 0, time.UTC)
	events := []AuditEvent{
		{
			EventType:      "skill_exec_allowed",
			SkillName:      "pdf",
			ScriptName:     "extract.py",
			ProfileID:      "analyst",
			SessionID:      "sess-1",
			Protocol:       "acp",
			IsolationLevel: "process",
		},
		{
			Timestamp:      fixedTime,
			EventType:      "skill_exec_denied",
			SkillName:      "pdf",
			ScriptName:     "escape.sh",
			ProfileID:      "analyst",
			IsolationLevel: "process",
			Reason:         "tool not allowed",
		},
		{
			EventType:      "skill_exec_completed",
			SkillName:      "pdf",
			ScriptName:     "extract.py",
			ProfileID:      "analyst",
			IsolationLevel: "process",
			DurationMs:     125,
		},
		{
			EventType:      "skill_exec_failed",
			SkillName:      "pdf",
			ScriptName:     "extract.py",
			ProfileID:      "analyst",
			IsolationLevel: "process",
			ExitCode:       2,
			DurationMs:     45,
			Reason:         "exit status 2",
		},
	}

	for _, ev := range events {
		require.NoError(t, logger.Record(ev))
	}

	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	require.Len(t, lines, len(events))

	for i, line := range lines {
		var got AuditEvent
		require.NoError(t, json.Unmarshal([]byte(line), &got))
		assert.False(t, got.Timestamp.IsZero(), "event %d timestamp must be set", i)
		assert.Equal(t, time.UTC, got.Timestamp.Location())
		if !events[i].Timestamp.IsZero() {
			assert.True(t, got.Timestamp.Equal(fixedTime))
		}
		assert.Equal(t, events[i].EventType, got.EventType)
		assert.Equal(t, events[i].SkillName, got.SkillName)
		assert.Equal(t, events[i].ScriptName, got.ScriptName)
		assert.Equal(t, events[i].ProfileID, got.ProfileID)
		assert.Equal(t, events[i].SessionID, got.SessionID)
		assert.Equal(t, events[i].Protocol, got.Protocol)
		assert.Equal(t, events[i].IsolationLevel, got.IsolationLevel)
		assert.Equal(t, events[i].ExitCode, got.ExitCode)
		assert.Equal(t, events[i].DurationMs, got.DurationMs)
		assert.Equal(t, events[i].Reason, got.Reason)
	}

	// Verify omitempty excludes empty optional fields on minimal event.
	assert.NotContains(t, lines[2], `"session_id"`)
	assert.NotContains(t, lines[2], `"protocol"`)
	assert.NotContains(t, lines[2], `"exit_code"`)
	assert.NotContains(t, lines[2], `"reason"`)
}

func TestAuditLogger_Redaction(t *testing.T) {
	const (
		sessionID = "bffab4c3-9d88-4349-9131-824401265021"
		secret    = "sk-proj-1234567890abcdefghij1234567890abcdefghijklmnop"
	)

	logPath := filepath.Join(t.TempDir(), "audit.jsonl")
	logger, err := NewAuditLogger(logPath)
	require.NoError(t, err)

	require.NoError(t, logger.Record(AuditEvent{
		EventType:      "skill_exec_failed",
		SkillName:      "api",
		ScriptName:     "call.sh",
		ProfileID:      "prod",
		SessionID:      sessionID,
		IsolationLevel: "process",
		ExitCode:       1,
		Reason:         "auth failed with " + secret,
	}))

	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	text := string(raw)
	assert.Contains(t, text, `"session_id":"`+sessionID+`"`, "structural session_id must round-trip verbatim")
	assert.NotContains(t, text, secret, "credential in reason must be redacted")
}

func TestAuditLogger_Uninitialized(t *testing.T) {
	var nilLogger *AuditLogger
	require.Error(t, nilLogger.Record(AuditEvent{EventType: "skill_exec_allowed"}))

	empty := &AuditLogger{}
	require.Error(t, empty.Record(AuditEvent{EventType: "skill_exec_allowed"}))
}

func TestAuditLogger_ConcurrentRecord(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "audit.jsonl")
	logger, err := NewAuditLogger(logPath)
	require.NoError(t, err)

	const workers = 10
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs <- logger.Record(AuditEvent{
				EventType:      "skill_exec_completed",
				SkillName:      "concurrent",
				ScriptName:     "run.sh",
				ProfileID:      "p",
				IsolationLevel: "process",
				DurationMs:     int64(idx + 1),
			})
		}(i)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}

	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	require.Len(t, lines, workers)
	for _, line := range lines {
		var ev AuditEvent
		require.NoError(t, json.Unmarshal([]byte(line), &ev))
		assert.Equal(t, "concurrent", ev.SkillName)
	}
}
