package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"hop.top/aps/internal/core"
	"hop.top/aps/internal/logging"
)

// Audit event types recorded by AuditLogger.
const (
	AuditEventAllowed   = "skill_exec_allowed"
	AuditEventDenied    = "skill_exec_denied"
	AuditEventCompleted = "skill_exec_completed"
	AuditEventFailed    = "skill_exec_failed"
)

// AuditEvent captures a skill execution security decision or outcome.
type AuditEvent struct {
	Timestamp      time.Time `json:"timestamp"`
	EventType      string    `json:"event_type"`
	SkillName      string    `json:"skill_name"`
	ScriptName     string    `json:"script_name"`
	ProfileID      string    `json:"profile_id"`
	SessionID      string    `json:"session_id,omitempty"`
	Protocol       string    `json:"protocol,omitempty"`
	IsolationLevel string    `json:"isolation_level"`
	ExitCode       int       `json:"exit_code,omitempty"`
	DurationMs     int64     `json:"duration_ms,omitempty"`
	Reason         string    `json:"reason,omitempty"`
}

// AuditLogger appends skill security audit events to a JSONL log file.
type AuditLogger struct {
	logFile string
	mu      sync.Mutex
}

// NewAuditLogger creates an AuditLogger targeting logPath. When logPath is
// empty, it defaults to <dataDir>/skills/audit.jsonl. The parent directory is
// created with 0700 permissions.
func NewAuditLogger(logPath string) (*AuditLogger, error) {
	if logPath == "" {
		dataDir, err := core.GetDataDir()
		if err != nil {
			return nil, fmt.Errorf("resolve data directory: %w", err)
		}
		logPath = filepath.Join(dataDir, "skills", "audit.jsonl")
	}

	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return nil, fmt.Errorf("create audit log directory: %w", err)
	}

	return &AuditLogger{logFile: logPath}, nil
}

// Record appends ev as a single redacted JSONL record to the audit log file
// with 0600 permissions.
func (a *AuditLogger) Record(ev AuditEvent) error {
	if a == nil || a.logFile == "" {
		return errors.New("audit logger is not initialized")
	}

	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}

	line, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("marshal audit event: %w", err)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	f, err := os.OpenFile(a.logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open audit log: %w", err)
	}

	w := logging.NewJSONLWriter(f)
	if _, err := w.Write(append(line, '\n')); err != nil {
		_ = f.Close()
		return fmt.Errorf("write audit event: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close audit log: %w", err)
	}

	return nil
}
