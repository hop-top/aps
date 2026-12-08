package acp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/aps/internal/core/protocol"
	"hop.top/aps/internal/skills"
)

// TestHandleSkillList tests the skill/list JSON-RPC method.
func TestHandleSkillList(t *testing.T) {
	// Setup test environment
	tmpDir := t.TempDir()

	t.Setenv("APS_DATA_PATH", filepath.Join(tmpDir, "data", "aps"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmpDir, "data"))

	// Create test skills in the profile path. On macOS the global
	// skills path intentionally follows Application Support instead of
	// XDG_DATA_HOME, while profile paths stay under APS_DATA_PATH.
	profileSkillsDir := filepath.Join(tmpDir, "data", "aps", "profiles", "testagent", "skills")
	require.NoError(t, os.MkdirAll(profileSkillsDir, 0o755))

	setupTestSkill(t, profileSkillsDir, "acp-skill-1")
	setupTestSkill(t, profileSkillsDir, "acp-skill-2")

	// Create mock core
	mockCore := &mockAPSCore{}

	server, err := NewServer("testagent", mockCore)
	require.NoError(t, err)

	tests := []struct {
		name             string
		params           SkillListParams
		expectedError    bool
		expectedMinCount int
	}{
		{
			name: "list skills with profile ID",
			params: SkillListParams{
				ProfileID: "testagent",
			},
			expectedError:    false,
			expectedMinCount: 2,
		},
		{
			name:             "list skills with default profile",
			params:           SkillListParams{},
			expectedError:    false,
			expectedMinCount: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &JSONRPCRequest{
				JSONRPC: "2.0",
				ID:      1,
				Method:  "skill/list",
				Params:  tt.params,
			}

			resp := server.handleSkillList(req)

			if tt.expectedError {
				assert.NotNil(t, resp.Error)
			} else {
				assert.Nil(t, resp.Error)
				assert.NotNil(t, resp.Result)

				resultMap, ok := resp.Result.(map[string]interface{})
				require.True(t, ok)

				skills, ok := resultMap["skills"].([]SkillSummary)
				require.True(t, ok)

				assert.GreaterOrEqual(t, len(skills), tt.expectedMinCount)
			}
		})
	}
}

// TestHandleSkillGet tests the skill/get JSON-RPC method.
func TestHandleSkillGet(t *testing.T) {
	// Setup test environment
	tmpDir := t.TempDir()

	t.Setenv("APS_DATA_PATH", filepath.Join(tmpDir, "data", "aps"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmpDir, "data"))

	// Create test skill
	profileSkillsDir := filepath.Join(tmpDir, "data", "aps", "profiles", "testagent", "skills")
	require.NoError(t, os.MkdirAll(profileSkillsDir, 0o755))

	setupTestSkill(t, profileSkillsDir, "acp-skill")

	// Create mock core
	mockCore := &mockAPSCore{}

	server, err := NewServer("testagent", mockCore)
	require.NoError(t, err)

	tests := []struct {
		name          string
		params        SkillGetParams
		expectedError bool
		expectedSkill string
	}{
		{
			name: "get skill successfully",
			params: SkillGetParams{
				SkillID:   "acp-skill",
				ProfileID: "testagent",
			},
			expectedError: false,
			expectedSkill: "acp-skill",
		},
		{
			name: "skill not found",
			params: SkillGetParams{
				SkillID:   "nonexistent",
				ProfileID: "testagent",
			},
			expectedError: true,
		},
		{
			name:          "missing skill ID",
			params:        SkillGetParams{},
			expectedError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &JSONRPCRequest{
				JSONRPC: "2.0",
				ID:      1,
				Method:  "skill/get",
				Params:  tt.params,
			}

			resp := server.handleSkillGet(req)

			if tt.expectedError {
				assert.NotNil(t, resp.Error)
			} else {
				assert.Nil(t, resp.Error)
				assert.NotNil(t, resp.Result)

				detail, ok := resp.Result.(SkillDetail)
				require.True(t, ok)

				assert.Equal(t, tt.expectedSkill, detail.ID)
				assert.NotEmpty(t, detail.Location)
			}
		})
	}
}

// TestHandleSkillInvoke tests the skill/invoke JSON-RPC method.
func TestHandleSkillInvoke(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", filepath.Join(tmpDir, "data", "aps"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmpDir, "data"))

	profileSkillsDir := filepath.Join(tmpDir, "data", "aps", "profiles", "testagent", "skills")
	require.NoError(t, os.MkdirAll(profileSkillsDir, 0o755))
	setupTestSkill(t, profileSkillsDir, "test-skill")
	require.NoError(t, os.WriteFile(
		filepath.Join(profileSkillsDir, "test-skill", "scripts", "process.sh"),
		[]byte("#!/bin/sh\nprintf 'skill=%s\\n' \"$APS_SKILL_ID\"\nprintf 'script=%s\\n' \"$APS_SKILL_SCRIPT\"\nprintf 'args=%s\\n' \"$APS_SKILL_ARGS_JSON\"\n"),
		0o755,
	))

	// Create mock core
	mockCore := &mockAPSCore{}

	server, err := NewServer("testagent", mockCore)
	require.NoError(t, err)

	// Create a test session
	session := server.sessionManager.CreateSession(
		"sess_123",
		"testagent",
		SessionModeDefault,
		nil,
		&protocol.SessionState{
			SessionID: "sess_123",
			ProfileID: "testagent",
		},
	)

	// Add permission for skill invocation
	session.AddPermissionRule(PermissionRule{
		Operation: "skill/invoke",
		Allowed:   true,
	})

	tests := []struct {
		name          string
		params        SkillInvokeParams
		expectedError bool
		expectedCode  ErrorCode
	}{
		{
			name: "invoke skill successfully",
			params: SkillInvokeParams{
				SkillID:   "test-skill",
				Script:    "process.sh",
				Args:      map[string]interface{}{"input": "test"},
				SessionID: "sess_123",
			},
			expectedError: false,
		},
		{
			name: "unknown skill",
			params: SkillInvokeParams{
				SkillID:   "missing-skill",
				Script:    "process.sh",
				SessionID: "sess_123",
			},
			expectedError: true,
			expectedCode:  ErrCodeResourceNotFound,
		},
		{
			name: "unknown script",
			params: SkillInvokeParams{
				SkillID:   "test-skill",
				Script:    "missing.sh",
				SessionID: "sess_123",
			},
			expectedError: true,
			expectedCode:  ErrCodeResourceNotFound,
		},
		{
			name: "script traversal is rejected",
			params: SkillInvokeParams{
				SkillID:   "test-skill",
				Script:    "../SKILL.md",
				SessionID: "sess_123",
			},
			expectedError: true,
			expectedCode:  ErrCodeResourceNotFound,
		},
		{
			name: "missing skill ID",
			params: SkillInvokeParams{
				Script:    "process.sh",
				SessionID: "sess_123",
			},
			expectedError: true,
			expectedCode:  ErrCodeInvalidParams,
		},
		{
			name: "missing script",
			params: SkillInvokeParams{
				SkillID:   "test-skill",
				SessionID: "sess_123",
			},
			expectedError: true,
			expectedCode:  ErrCodeInvalidParams,
		},
		{
			name: "missing session ID",
			params: SkillInvokeParams{
				SkillID: "test-skill",
				Script:  "process.sh",
			},
			expectedError: true,
			expectedCode:  ErrCodeInvalidParams,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &JSONRPCRequest{
				JSONRPC: "2.0",
				ID:      1,
				Method:  "skill/invoke",
				Params:  tt.params,
			}

			resp := server.handleSkillInvoke(req)

			if tt.expectedError {
				assert.NotNil(t, resp.Error)
				if tt.expectedCode != 0 {
					assert.Equal(t, tt.expectedCode, resp.Error.Code)
				}
			} else {
				assert.Nil(t, resp.Error)
				assert.NotNil(t, resp.Result)

				resultMap, ok := resp.Result.(map[string]interface{})
				require.True(t, ok)

				assert.NotEmpty(t, resultMap["runId"])
				assert.NotContains(t, resultMap["runId"], "placeholder")
				assert.NotEmpty(t, resultMap["terminalId"])
				assert.Equal(t, "test-skill", resultMap["skillId"])
				assert.Equal(t, "process.sh", resultMap["script"])

				terminalID, ok := resultMap["terminalId"].(string)
				require.True(t, ok)
				exitCode, err := server.terminalManager.WaitForExit(terminalID)
				require.NoError(t, err)
				assert.Equal(t, 0, exitCode)
				output, err := server.terminalManager.GetOutput(terminalID)
				require.NoError(t, err)
				assert.Contains(t, output, "skill=test-skill")
				assert.Contains(t, output, "script=process.sh")
				assert.Contains(t, output, `"input":"test"`)
			}
		})
	}
}

// Helper functions

func setupTestSkill(t *testing.T, baseDir, skillName string) {
	skillDir := filepath.Join(baseDir, skillName)
	require.NoError(t, os.MkdirAll(skillDir, 0o755))

	skillMd := `---
name: ` + skillName + `
description: Test skill for ACP testing
license: MIT
---

# ` + skillName + `

Test skill content.
`
	require.NoError(t, os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMd), 0o644))

	// Create scripts directory
	scriptsDir := filepath.Join(skillDir, "scripts")
	require.NoError(t, os.MkdirAll(scriptsDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(scriptsDir, "test.sh"), []byte("#!/bin/bash\necho test"), 0o755))

	// Create references directory
	refsDir := filepath.Join(skillDir, "references")
	require.NoError(t, os.MkdirAll(refsDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(refsDir, "REFERENCE.md"), []byte("# Reference\n\nTest reference."), 0o644))
}

func setupTestSkillWithFrontmatter(t *testing.T, baseDir, skillName, extraFrontmatter string) string {
	t.Helper()
	skillDir := filepath.Join(baseDir, skillName)
	require.NoError(t, os.MkdirAll(filepath.Join(skillDir, "scripts"), 0o755))

	skillMd := "---\nname: " + skillName + "\ndescription: Test skill for ACP security testing\n" + extraFrontmatter + "---\n\n# " + skillName + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillMd), 0o600))
	return skillDir
}

func writeACPTestProfile(t *testing.T, dataDir, profileID, profileYAML string) {
	t.Helper()
	profileDir := filepath.Join(dataDir, "profiles", profileID)
	require.NoError(t, os.MkdirAll(profileDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(profileDir, "profile.yaml"), []byte(profileYAML), 0o600))
}

func readACPAuditEvents(t *testing.T, dataDir string) []skills.AuditEvent {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dataDir, "skills", "audit.jsonl"))
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	events := make([]skills.AuditEvent, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ev skills.AuditEvent
		require.NoError(t, json.Unmarshal([]byte(line), &ev))
		events = append(events, ev)
	}
	return events
}

func newACPInvokeServer(t *testing.T, profileID string) *Server {
	t.Helper()
	server, err := NewServer(profileID, &mockAPSCore{})
	require.NoError(t, err)

	session := server.sessionManager.CreateSession(
		"sess_sec",
		profileID,
		SessionModeDefault,
		nil,
		&protocol.SessionState{
			SessionID: "sess_sec",
			ProfileID: profileID,
		},
	)
	session.AddPermissionRule(PermissionRule{
		Operation: "skill/invoke",
		Allowed:   true,
	})
	return server
}

func TestHandleSkillInvoke_SecurityGatesAndAudit(t *testing.T) {
	t.Run("refuses human profile", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data", "aps")
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		writeACPTestProfile(t, dataDir, "human-profile", "id: human-profile\ndisplay_name: Human\ntype: human\n")
		skillDir := setupTestSkillWithFrontmatter(t, filepath.Join(dataDir, "profiles", "human-profile", "skills"), "sec-skill", "")
		require.NoError(t, os.WriteFile(filepath.Join(skillDir, "scripts", "run.sh"), []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o750))

		server := newACPInvokeServer(t, "human-profile")
		resp := server.handleSkillInvoke(&JSONRPCRequest{
			JSONRPC: "2.0",
			ID:      1,
			Method:  "skill/invoke",
			Params:  SkillInvokeParams{SkillID: "sec-skill", Script: "run.sh", SessionID: "sess_sec"},
		})

		require.NotNil(t, resp.Error)
		assert.Equal(t, ErrCodePermissionDenied, resp.Error.Code)
		_, statErr := os.Stat(marker)
		assert.True(t, errors.Is(statErr, os.ErrNotExist))

		events := readACPAuditEvents(t, dataDir)
		require.NotEmpty(t, events)
		assert.Equal(t, skills.AuditEventDenied, events[len(events)-1].EventType)
		assert.Equal(t, "acp", events[len(events)-1].Protocol)
	})

	t.Run("refuses container isolation profile", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data", "aps")
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		writeACPTestProfile(t, dataDir, "container-profile", "id: container-profile\ndisplay_name: Container\nisolation:\n  level: container\n  container:\n    image: alpine:latest\n")
		skillDir := setupTestSkillWithFrontmatter(t, filepath.Join(dataDir, "profiles", "container-profile", "skills"), "sec-skill", "")
		require.NoError(t, os.WriteFile(filepath.Join(skillDir, "scripts", "run.sh"), []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o750))

		server := newACPInvokeServer(t, "container-profile")
		resp := server.handleSkillInvoke(&JSONRPCRequest{
			JSONRPC: "2.0",
			ID:      1,
			Method:  "skill/invoke",
			Params:  SkillInvokeParams{SkillID: "sec-skill", Script: "run.sh", SessionID: "sess_sec"},
		})

		require.NotNil(t, resp.Error)
		assert.Equal(t, ErrCodePermissionDenied, resp.Error.Code)
		_, statErr := os.Stat(marker)
		assert.True(t, errors.Is(statErr, os.ErrNotExist))

		events := readACPAuditEvents(t, dataDir)
		require.NotEmpty(t, events)
		assert.Equal(t, skills.AuditEventDenied, events[len(events)-1].EventType)
	})

	t.Run("refuses platform isolation profile", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data", "aps")
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		writeACPTestProfile(t, dataDir, "platform-profile", "id: platform-profile\ndisplay_name: Platform\nisolation:\n  level: platform\n")
		skillDir := setupTestSkillWithFrontmatter(t, filepath.Join(dataDir, "profiles", "platform-profile", "skills"), "sec-skill", "")
		require.NoError(t, os.WriteFile(filepath.Join(skillDir, "scripts", "run.sh"), []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o750))

		server := newACPInvokeServer(t, "platform-profile")
		resp := server.handleSkillInvoke(&JSONRPCRequest{
			JSONRPC: "2.0",
			ID:      1,
			Method:  "skill/invoke",
			Params:  SkillInvokeParams{SkillID: "sec-skill", Script: "run.sh", SessionID: "sess_sec"},
		})

		require.NotNil(t, resp.Error)
		assert.Equal(t, ErrCodePermissionDenied, resp.Error.Code)
		_, statErr := os.Stat(marker)
		assert.True(t, errors.Is(statErr, os.ErrNotExist))

		events := readACPAuditEvents(t, dataDir)
		require.NotEmpty(t, events)
		assert.Equal(t, skills.AuditEventDenied, events[len(events)-1].EventType)
	})

	t.Run("refuses symlinked script", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data", "aps")
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		skillDir := setupTestSkillWithFrontmatter(t, filepath.Join(dataDir, "profiles", "testagent", "skills"), "sec-skill", "")
		outside := filepath.Join(t.TempDir(), "outside.sh")
		require.NoError(t, os.WriteFile(outside, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o750))
		require.NoError(t, os.Symlink(outside, filepath.Join(skillDir, "scripts", "link.sh")))

		server := newACPInvokeServer(t, "testagent")
		resp := server.handleSkillInvoke(&JSONRPCRequest{
			JSONRPC: "2.0",
			ID:      1,
			Method:  "skill/invoke",
			Params:  SkillInvokeParams{SkillID: "sec-skill", Script: "link.sh", SessionID: "sess_sec"},
		})

		require.NotNil(t, resp.Error)
		assert.Equal(t, ErrCodePermissionDenied, resp.Error.Code)
		_, statErr := os.Stat(marker)
		assert.True(t, errors.Is(statErr, os.ErrNotExist))

		events := readACPAuditEvents(t, dataDir)
		require.NotEmpty(t, events)
		assert.Equal(t, skills.AuditEventDenied, events[len(events)-1].EventType)
	})

	t.Run("refuses world-writable script", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX permission bits not enforced on Windows")
		}
		dataDir := filepath.Join(t.TempDir(), "data", "aps")
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		skillDir := setupTestSkillWithFrontmatter(t, filepath.Join(dataDir, "profiles", "testagent", "skills"), "sec-skill", "")
		scriptPath := filepath.Join(skillDir, "scripts", "open.sh")
		require.NoError(t, os.WriteFile(scriptPath, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o750))
		require.NoError(t, os.Chmod(scriptPath, 0o777))

		server := newACPInvokeServer(t, "testagent")
		resp := server.handleSkillInvoke(&JSONRPCRequest{
			JSONRPC: "2.0",
			ID:      1,
			Method:  "skill/invoke",
			Params:  SkillInvokeParams{SkillID: "sec-skill", Script: "open.sh", SessionID: "sess_sec"},
		})

		require.NotNil(t, resp.Error)
		assert.Equal(t, ErrCodePermissionDenied, resp.Error.Code)
		_, statErr := os.Stat(marker)
		assert.True(t, errors.Is(statErr, os.ErrNotExist))

		events := readACPAuditEvents(t, dataDir)
		require.NotEmpty(t, events)
		assert.Equal(t, skills.AuditEventDenied, events[len(events)-1].EventType)
	})

	t.Run("refuses disallowed skill allowed-tools", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data", "aps")
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		skillDir := setupTestSkillWithFrontmatter(t, filepath.Join(dataDir, "profiles", "testagent", "skills"), "sec-skill", "allowed-tools: python\n")
		require.NoError(t, os.WriteFile(filepath.Join(skillDir, "scripts", "run.sh"), []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o750))

		server := newACPInvokeServer(t, "testagent")
		resp := server.handleSkillInvoke(&JSONRPCRequest{
			JSONRPC: "2.0",
			ID:      1,
			Method:  "skill/invoke",
			Params:  SkillInvokeParams{SkillID: "sec-skill", Script: "run.sh", SessionID: "sess_sec"},
		})

		require.NotNil(t, resp.Error)
		assert.Equal(t, ErrCodePermissionDenied, resp.Error.Code)
		_, statErr := os.Stat(marker)
		assert.True(t, errors.Is(statErr, os.ErrNotExist))

		events := readACPAuditEvents(t, dataDir)
		require.NotEmpty(t, events)
		assert.Equal(t, skills.AuditEventDenied, events[len(events)-1].EventType)
	})

	t.Run("refuses disallowed profile scope tools", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data", "aps")
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		writeACPTestProfile(t, dataDir, "scoped-agent", "id: scoped-agent\ndisplay_name: Scoped\nscope:\n  tools:\n    - python\n")
		skillDir := setupTestSkillWithFrontmatter(t, filepath.Join(dataDir, "profiles", "scoped-agent", "skills"), "sec-skill", "")
		require.NoError(t, os.WriteFile(filepath.Join(skillDir, "scripts", "run.sh"), []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o750))

		server := newACPInvokeServer(t, "scoped-agent")
		resp := server.handleSkillInvoke(&JSONRPCRequest{
			JSONRPC: "2.0",
			ID:      1,
			Method:  "skill/invoke",
			Params:  SkillInvokeParams{SkillID: "sec-skill", Script: "run.sh", SessionID: "sess_sec"},
		})

		require.NotNil(t, resp.Error)
		assert.Equal(t, ErrCodePermissionDenied, resp.Error.Code)
		_, statErr := os.Stat(marker)
		assert.True(t, errors.Is(statErr, os.ErrNotExist))

		events := readACPAuditEvents(t, dataDir)
		require.NotEmpty(t, events)
		assert.Equal(t, skills.AuditEventDenied, events[len(events)-1].EventType)
	})

	t.Run("runs non-executable sh via resolved interpreter and audits allowed", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data", "aps")
		t.Setenv("APS_DATA_PATH", dataDir)

		writeACPTestProfile(t, dataDir, "ok-agent", "id: ok-agent\ndisplay_name: OK\nscope:\n  tools:\n    - bash\n")
		skillDir := setupTestSkillWithFrontmatter(t, filepath.Join(dataDir, "profiles", "ok-agent", "skills"), "interp-skill", "allowed-tools: Bash(echo:*)\n")
		// Intentionally omit +x so execution must go through the resolved sh interpreter.
		require.NoError(t, os.WriteFile(
			filepath.Join(skillDir, "scripts", "hello.sh"),
			[]byte("printf 'hello-via-interp\\n'\n"),
			0o640,
		))

		server := newACPInvokeServer(t, "ok-agent")
		resp := server.handleSkillInvoke(&JSONRPCRequest{
			JSONRPC: "2.0",
			ID:      1,
			Method:  "skill/invoke",
			Params:  SkillInvokeParams{SkillID: "interp-skill", Script: "hello.sh", SessionID: "sess_sec"},
		})

		require.Nil(t, resp.Error)
		resultMap, ok := resp.Result.(map[string]interface{})
		require.True(t, ok)
		terminalID, ok := resultMap["terminalId"].(string)
		require.True(t, ok)

		exitCode, err := server.terminalManager.WaitForExit(terminalID)
		require.NoError(t, err)
		assert.Equal(t, 0, exitCode)

		out, err := server.terminalManager.GetOutput(terminalID)
		require.NoError(t, err)
		assert.Contains(t, out, "hello-via-interp")

		events := readACPAuditEvents(t, dataDir)
		require.NotEmpty(t, events)
		last := events[len(events)-1]
		assert.Equal(t, skills.AuditEventAllowed, last.EventType)
		assert.Equal(t, "acp", last.Protocol)
		assert.Equal(t, "process", last.IsolationLevel)
		assert.Equal(t, "interp-skill", last.SkillName)
		assert.Equal(t, "hello.sh", last.ScriptName)
		assert.Equal(t, "ok-agent", last.ProfileID)
		assert.Equal(t, "sess_sec", last.SessionID)
	})
}
