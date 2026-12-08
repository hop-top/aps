package skills

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"hop.top/aps/internal/core"
)

func setupTestEnv(t *testing.T) string {
	t.Helper()
	tmpDir := t.TempDir()
	xdgData := filepath.Join(tmpDir, "xdg-data")
	homeDir := filepath.Join(tmpDir, "home")
	if err := os.MkdirAll(xdgData, 0o755); err != nil {
		t.Fatalf("mkdir xdg-data: %v", err)
	}
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		t.Fatalf("mkdir home: %v", err)
	}
	t.Setenv("XDG_DATA_HOME", xdgData)
	t.Setenv("HOME", homeDir)
	return filepath.Join(xdgData, "aps")
}

func createTestSkill(t *testing.T, name string, scripts map[string]string) *Skill {
	t.Helper()
	baseDir := filepath.Join(t.TempDir(), name)
	scriptsDir := filepath.Join(baseDir, "scripts")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatalf("mkdir scripts: %v", err)
	}
	skillMD := "---\nname: " + name + "\ndescription: test skill\n---\n\nbody\n"
	if err := os.WriteFile(filepath.Join(baseDir, "SKILL.md"), []byte(skillMD), 0o600); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}
	for scriptName, content := range scripts {
		scriptPath := filepath.Join(scriptsDir, scriptName)
		if err := os.WriteFile(scriptPath, []byte(content), 0o700); err != nil {
			t.Fatalf("write script %s: %v", scriptName, err)
		}
	}
	skill, err := ParseSkill(baseDir)
	if err != nil {
		t.Fatalf("ParseSkill: %v", err)
	}
	return skill
}

func writeTestProfile(t *testing.T, dataDir, profileID, profileYAML, secretsEnv string) (string, string) {
	t.Helper()
	profileDir := filepath.Join(dataDir, "profiles", profileID)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatalf("mkdir profile dir: %v", err)
	}
	profilePath := filepath.Join(profileDir, "profile.yaml")
	if err := os.WriteFile(profilePath, []byte(profileYAML), 0o600); err != nil {
		t.Fatalf("write profile.yaml: %v", err)
	}
	if secretsEnv != "" {
		secretsPath := filepath.Join(profileDir, "secrets.env")
		if err := os.WriteFile(secretsPath, []byte(secretsEnv), 0o600); err != nil {
			t.Fatalf("write secrets.env: %v", err)
		}
	}
	return profileDir, profilePath
}

func TestExecutor_ExecuteShellScript(t *testing.T) {
	setupTestEnv(t)

	skill := createTestSkill(t, "echo-skill", map[string]string{
		"run.sh": `#!/bin/sh
stdin_val=$(cat)
printf 'arg1=%s arg2=%s\n' "$1" "$2"
printf 'profile=%s session=%s\n' "$APS_PROFILE_ID" "$APS_SESSION_ID"
printf 'name=%s id=%s script=%s dir=%s\n' "$APS_SKILL_NAME" "$APS_SKILL_ID" "$APS_SKILL_SCRIPT" "$APS_SKILL_DIR"
printf 'params=%s\n' "$APS_SKILL_ARGS_JSON"
printf 'extra=%s stdin=%s\n' "$CUSTOM_EXTRA" "$stdin_val"
printf 'err-line\n' >&2
`,
	})

	telemetryLog := filepath.Join(t.TempDir(), "telemetry.jsonl")
	cfg := DefaultConfig()
	cfg.Telemetry = TelemetryConfig{
		Enabled:  true,
		EventLog: telemetryLog,
	}

	var audited bool
	var auditedDenied bool
	var auditedLevel core.IsolationLevel
	var auditedErr error
	var auditedRes *ExecuteResult

	execEngine := NewExecutor(cfg).WithAuditor(func(_ ExecuteRequest, level core.IsolationLevel, res *ExecuteResult, runErr error, denied bool) {
		audited = true
		auditedDenied = denied
		auditedLevel = level
		auditedErr = runErr
		auditedRes = res
	})

	var teeOut, teeErr bytes.Buffer
	res, err := execEngine.Execute(context.Background(), ExecuteRequest{
		ProfileID:  "unprofiled-id",
		SessionID:  "sess-123",
		Skill:      skill,
		ScriptName: "run.sh",
		Args:       []string{"hello", "world"},
		Params: map[string]interface{}{
			"mode":  "fast",
			"count": 3,
		},
		ExtraEnv: map[string]string{
			"CUSTOM_EXTRA": "extra-value",
		},
		Stdin:  strings.NewReader("from-stdin"),
		Stdout: &teeOut,
		Stderr: &teeErr,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if res.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0", res.ExitCode)
	}
	if res.IsolationLevel != core.IsolationProcess {
		t.Errorf("IsolationLevel = %q, want %q", res.IsolationLevel, core.IsolationProcess)
	}
	if res.Duration <= 0 {
		t.Errorf("Duration = %v, want > 0", res.Duration)
	}

	for _, want := range []string{
		"arg1=hello arg2=world",
		"profile=unprofiled-id session=sess-123",
		"name=echo-skill id=echo-skill script=run.sh dir=" + skill.BasePath,
		"extra=extra-value stdin=from-stdin",
	} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("Stdout missing %q:\n%s", want, res.Stdout)
		}
	}

	// Verify APS_SKILL_ARGS_JSON decoded properly.
	var paramsLine string
	for _, line := range strings.Split(res.Stdout, "\n") {
		if strings.HasPrefix(line, "params=") {
			paramsLine = strings.TrimPrefix(line, "params=")
			break
		}
	}
	var gotParams map[string]interface{}
	if err := json.Unmarshal([]byte(paramsLine), &gotParams); err != nil {
		t.Fatalf("unmarshal params JSON %q: %v", paramsLine, err)
	}
	if gotParams["mode"] != "fast" || gotParams["count"] != float64(3) {
		t.Errorf("gotParams = %#v, want mode=fast count=3", gotParams)
	}

	if strings.TrimSpace(res.Stderr) != "err-line" {
		t.Errorf("Stderr = %q, want %q", res.Stderr, "err-line\n")
	}
	if teeOut.String() != res.Stdout {
		t.Errorf("caller stdout tee mismatch: got %q, want %q", teeOut.String(), res.Stdout)
	}
	if teeErr.String() != res.Stderr {
		t.Errorf("caller stderr tee mismatch: got %q, want %q", teeErr.String(), res.Stderr)
	}

	if !audited || auditedDenied || auditedErr != nil || auditedLevel != core.IsolationProcess || auditedRes != res {
		t.Errorf("unexpected audit callback: audited=%v denied=%v err=%v level=%q", audited, auditedDenied, auditedErr, auditedLevel)
	}

	telData, err := os.ReadFile(telemetryLog)
	if err != nil {
		t.Fatalf("read telemetry log: %v", err)
	}
	telText := string(telData)
	if !strings.Contains(telText, `"event_type":"skill_invoked"`) || !strings.Contains(telText, `"event_type":"skill_completed"`) {
		t.Errorf("telemetry missing expected events:\n%s", telText)
	}
	if !strings.Contains(telText, `"protocol":"cli"`) {
		t.Errorf("telemetry missing default cli protocol:\n%s", telText)
	}
}

func TestExecutor_ProfileEnvAllowlistAndMissingProfile(t *testing.T) {
	dataDir := setupTestEnv(t)

	profileDir, profilePath := writeTestProfile(t, dataDir, "env-agent", `id: env-agent
display_name: Env Agent
env:
  passthrough:
    - ALLOWED_CALLER_VAR
`, "")

	t.Setenv("ALLOWED_CALLER_VAR", "permitted-val")
	t.Setenv("UNLISTED_CALLER_VAR", "must-be-stripped")

	skill := createTestSkill(t, "env-skill", map[string]string{
		"check.sh": `#!/bin/sh
printf 'allowed=%s\n' "$ALLOWED_CALLER_VAR"
printf 'unlisted=%s\n' "$UNLISTED_CALLER_VAR"
printf 'profile_id=%s\n' "$APS_PROFILE_ID"
printf 'profile_dir=%s\n' "$APS_PROFILE_DIR"
printf 'profile_yaml=%s\n' "$APS_PROFILE_YAML"
`,
	})

	execEngine := NewExecutor(&Config{Telemetry: TelemetryConfig{Enabled: false}})

	t.Run("honors profile passthrough and strips unlisted caller env", func(t *testing.T) {
		res, err := execEngine.Execute(context.Background(), ExecuteRequest{
			ProfileID:  "env-agent",
			Skill:      skill,
			ScriptName: "check.sh",
		})
		if err != nil {
			t.Fatalf("Execute failed: %v", err)
		}
		if !strings.Contains(res.Stdout, "allowed=permitted-val\n") {
			t.Errorf("expected ALLOWED_CALLER_VAR to pass through:\n%s", res.Stdout)
		}
		if !strings.Contains(res.Stdout, "unlisted=\n") {
			t.Errorf("expected UNLISTED_CALLER_VAR to be stripped:\n%s", res.Stdout)
		}
		if !strings.Contains(res.Stdout, "profile_dir="+profileDir+"\n") {
			t.Errorf("expected APS_PROFILE_DIR=%s:\n%s", profileDir, res.Stdout)
		}
		if !strings.Contains(res.Stdout, "profile_yaml="+profilePath+"\n") {
			t.Errorf("expected APS_PROFILE_YAML=%s:\n%s", profilePath, res.Stdout)
		}
	})

	t.Run("tolerates missing profile.yaml", func(t *testing.T) {
		res, err := execEngine.Execute(context.Background(), ExecuteRequest{
			ProfileID:  "does-not-exist",
			Skill:      skill,
			ScriptName: "check.sh",
		})
		if err != nil {
			t.Fatalf("Execute failed for missing profile: %v", err)
		}
		if !strings.Contains(res.Stdout, "profile_id=does-not-exist\n") {
			t.Errorf("expected APS_PROFILE_ID to be set:\n%s", res.Stdout)
		}
		if !strings.Contains(res.Stdout, "allowed=\n") || !strings.Contains(res.Stdout, "unlisted=\n") {
			t.Errorf("expected default env hygiene when profile missing:\n%s", res.Stdout)
		}
	})
}

func TestExecutor_ProfileGuardsBeforeSpawn(t *testing.T) {
	dataDir := setupTestEnv(t)

	writeTestProfile(t, dataDir, "human-person", `id: human-person
display_name: Human Entry
type: human
`, "")
	writeTestProfile(t, dataDir, "container-agent", `id: container-agent
display_name: Container Agent
isolation:
  level: container
  container:
    image: alpine:latest
`, "")
	writeTestProfile(t, dataDir, "platform-agent", `id: platform-agent
display_name: Platform Agent
isolation:
  level: platform
`, "")

	cases := []struct {
		name      string
		profileID string
		wantErr   string
	}{
		{
			name:      "refuses human profile",
			profileID: "human-person",
			wantErr:   "human",
		},
		{
			name:      "refuses container isolation profile",
			profileID: "container-agent",
			wantErr:   "container isolation not yet implemented",
		},
		{
			name:      "refuses platform isolation profile",
			profileID: "platform-agent",
			wantErr:   "platform isolation not yet implemented",
		},
	}

	execEngine := NewExecutor(&Config{Telemetry: TelemetryConfig{Enabled: false}})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "spawned")
			skill := createTestSkill(t, "guard-skill", map[string]string{
				"touch.sh": "#!/bin/sh\ntouch '" + marker + "'\n",
			})

			res, err := execEngine.Execute(context.Background(), ExecuteRequest{
				ProfileID:  tc.profileID,
				Skill:      skill,
				ScriptName: "touch.sh",
			})
			if err == nil {
				t.Fatalf("expected error for %s, got nil (res=%+v)", tc.profileID, res)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
			if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("script should not have been spawned (marker stat err=%v)", statErr)
			}
		})
	}
}

func TestExecutor_PreFlightDenialAuditsWithoutSpawn(t *testing.T) {
	setupTestEnv(t)

	marker := filepath.Join(t.TempDir(), "spawned")
	skill := createTestSkill(t, "preflight-skill", map[string]string{
		"run.sh": "#!/bin/sh\ntouch '" + marker + "'\n",
	})

	denyErr := errors.New("policy blocked script")
	var auditCalls int
	var gotDenied bool
	var gotErr error
	var gotRes *ExecuteResult
	var gotLevel core.IsolationLevel

	execEngine := NewExecutor(&Config{Telemetry: TelemetryConfig{Enabled: false}}).
		WithPreFlight(func(_ context.Context, _ ExecuteRequest, _ *core.Profile, _, _ string) (core.IsolationLevel, error) {
			return core.IsolationProcess, denyErr
		}).
		WithAuditor(func(_ ExecuteRequest, level core.IsolationLevel, res *ExecuteResult, runErr error, denied bool) {
			auditCalls++
			gotLevel = level
			gotRes = res
			gotErr = runErr
			gotDenied = denied
		})

	res, err := execEngine.Execute(context.Background(), ExecuteRequest{
		ProfileID:  "any-profile",
		Skill:      skill,
		ScriptName: "run.sh",
	})
	if err == nil {
		t.Fatal("expected pre-flight denial error, got nil")
	}
	if !errors.Is(err, denyErr) {
		t.Errorf("err = %v, want wrapped %v", err, denyErr)
	}
	if res != nil {
		t.Errorf("res = %+v, want nil on denial", res)
	}
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("script should not have been spawned on pre-flight denial")
	}
	if auditCalls != 1 || !gotDenied || gotRes != nil || !errors.Is(gotErr, denyErr) || gotLevel != core.IsolationProcess {
		t.Errorf("unexpected audit: calls=%d denied=%v res=%v err=%v level=%q", auditCalls, gotDenied, gotRes, gotErr, gotLevel)
	}
}

func TestExecutor_SecretsInjectionReplacementAndRedaction(t *testing.T) {
	dataDir := setupTestEnv(t)

	const (
		apiKeyVal   = "custom-secret-token-9f8e7d6c"
		providerKey = "sk-proj-AbCdEfGhIjKlMnOpQrStUvWxYz012345"
	)

	writeTestProfile(t, dataDir, "secret-agent", `id: secret-agent
display_name: Secret Agent
`, "API_KEY="+apiKeyVal+"\nPROVIDER_KEY="+providerKey+"\n")

	skill := createTestSkill(t, "secret-skill", map[string]string{
		"leak.sh": `#!/bin/sh
# Verify inside the process that secrets were injected and placeholders replaced.
if [ "$API_KEY" = "` + apiKeyVal + `" ]; then
  echo "env_api_ok=true"
fi
if [ "$1" = "key=` + apiKeyVal + `" ]; then
  echo "arg1_ok=true"
fi
if [ "$2" = "` + providerKey + `" ]; then
  echo "arg2_ok=true"
fi
case "$APS_SKILL_ARGS_JSON" in
  *"` + apiKeyVal + `"*) echo "params_ok=true" ;;
esac
# Deliberately echo raw secrets to stdout and stderr to test redaction.
printf 'stdout secret=%s provider=%s\n' "$API_KEY" "$PROVIDER_KEY"
printf 'stderr secret=%s provider=%s\n' "$API_KEY" "$PROVIDER_KEY" >&2
if [ "$FAIL_NOW" = "1" ]; then
  exit 7
fi
`,
	})

	telemetryLog := filepath.Join(t.TempDir(), "telemetry.jsonl")
	cfg := DefaultConfig()
	cfg.Telemetry = TelemetryConfig{
		Enabled:  true,
		EventLog: telemetryLog,
	}

	execEngine := NewExecutor(cfg)

	origArgs := []string{"key=${SECRET:API_KEY}", "${SECRET:PROVIDER_KEY}"}
	origParams := map[string]interface{}{
		"api_key": "${SECRET:API_KEY}",
		"nested": map[string]interface{}{
			"header": "Bearer ${SECRET:PROVIDER_KEY}",
		},
	}

	var teeOut, teeErr bytes.Buffer
	res, err := execEngine.Execute(context.Background(), ExecuteRequest{
		ProfileID:  "secret-agent",
		Skill:      skill,
		ScriptName: "leak.sh",
		Args:       origArgs,
		Params:     origParams,
		Stdout:     &teeOut,
		Stderr:     &teeErr,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	for _, marker := range []string{"env_api_ok=true", "arg1_ok=true", "arg2_ok=true", "params_ok=true"} {
		if !strings.Contains(res.Stdout, marker) {
			t.Errorf("expected script to confirm %s; stdout:\n%s", marker, res.Stdout)
		}
	}

	// Caller inputs must not have been mutated.
	if origArgs[0] != "key=${SECRET:API_KEY}" || origParams["api_key"] != "${SECRET:API_KEY}" {
		t.Errorf("caller args/params were mutated: args=%v params=%v", origArgs, origParams)
	}

	// Raw secrets must be absent from captured output and caller tees.
	for name, content := range map[string]string{
		"res.Stdout": res.Stdout,
		"res.Stderr": res.Stderr,
		"teeOut":     teeOut.String(),
		"teeErr":     teeErr.String(),
	} {
		if strings.Contains(content, apiKeyVal) {
			t.Errorf("%s leaked API_KEY:\n%s", name, content)
		}
		if strings.Contains(content, providerKey) {
			t.Errorf("%s leaked PROVIDER_KEY:\n%s", name, content)
		}
	}

	// Also test failing execution telemetry does not leak secrets.
	_, failErr := execEngine.Execute(context.Background(), ExecuteRequest{
		ProfileID:  "secret-agent",
		Skill:      skill,
		ScriptName: "leak.sh",
		Args:       origArgs,
		Params:     origParams,
		ExtraEnv:   map[string]string{"FAIL_NOW": "1"},
	})
	if failErr == nil {
		t.Fatal("expected failing script error, got nil")
	}
	if strings.Contains(failErr.Error(), apiKeyVal) || strings.Contains(failErr.Error(), providerKey) {
		t.Errorf("returned error leaked secret: %v", failErr)
	}

	telBytes, err := os.ReadFile(telemetryLog)
	if err != nil {
		t.Fatalf("read telemetry log: %v", err)
	}
	telText := string(telBytes)
	if strings.Contains(telText, apiKeyVal) || strings.Contains(telText, providerKey) {
		t.Errorf("telemetry log leaked secret:\n%s", telText)
	}
	if !strings.Contains(telText, `"event_type":"skill_failed"`) {
		t.Errorf("telemetry log missing skill_failed event:\n%s", telText)
	}
}

func TestExecutor_TimeoutKillsHungScript(t *testing.T) {
	setupTestEnv(t)

	skill := createTestSkill(t, "hang-skill", map[string]string{
		"hang.sh": "#!/bin/sh\nsleep 30\n",
	})

	execEngine := NewExecutor(&Config{Telemetry: TelemetryConfig{Enabled: false}})

	start := time.Now()
	_, err := execEngine.Execute(context.Background(), ExecuteRequest{
		Skill:      skill,
		ScriptName: "hang.sh",
		Timeout:    150 * time.Millisecond,
	})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 5*time.Second {
		t.Errorf("timeout took too long to return: %v", elapsed)
	}
}

func TestExecutor_OutputCapBoundsCapturedStdout(t *testing.T) {
	setupTestEnv(t)

	skill := createTestSkill(t, "loud-skill", map[string]string{
		"loud.sh": "#!/bin/sh\nawk 'BEGIN { for (i = 0; i < 4096; i++) printf \"A\" }'\n",
	})

	execEngine := NewExecutor(&Config{Telemetry: TelemetryConfig{Enabled: false}})

	const capBytes = 128
	res, err := execEngine.Execute(context.Background(), ExecuteRequest{
		Skill:          skill,
		ScriptName:     "loud.sh",
		MaxOutputBytes: capBytes,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if res.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0", res.ExitCode)
	}
	if len(res.Stdout) != capBytes {
		t.Errorf("len(Stdout) = %d, want %d", len(res.Stdout), capBytes)
	}
}

func TestExecutor_NonZeroExitPreservesExitError(t *testing.T) {
	setupTestEnv(t)

	skill := createTestSkill(t, "fail-skill", map[string]string{
		"fail.sh": "#!/bin/sh\necho 'boom' >&2\nexit 42\n",
	})

	execEngine := NewExecutor(&Config{Telemetry: TelemetryConfig{Enabled: false}})

	res, err := execEngine.Execute(context.Background(), ExecuteRequest{
		Skill:      skill,
		ScriptName: "fail.sh",
	})
	if err == nil {
		t.Fatal("expected non-zero exit error, got nil")
	}
	if res == nil {
		t.Fatal("expected non-nil ExecuteResult on non-zero exit")
	}
	if res.ExitCode != 42 {
		t.Errorf("res.ExitCode = %d, want 42", res.ExitCode)
	}
	if !strings.Contains(res.Stderr, "boom") {
		t.Errorf("res.Stderr = %q, want substring %q", res.Stderr, "boom")
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("errors.As(*exec.ExitError) = false for err: %v", err)
	}
	if exitErr.ExitCode() != 42 {
		t.Errorf("exitErr.ExitCode() = %d, want 42", exitErr.ExitCode())
	}
}

func TestExecutor_DefaultSafePathValidation(t *testing.T) {
	setupTestEnv(t)

	skill := createTestSkill(t, "path-skill", map[string]string{
		"ok.sh": "#!/bin/sh\necho ok\n",
	})
	// Create a subdirectory and a symlink inside scripts/.
	subDir := filepath.Join(skill.BasePath, "scripts", "subdir")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}
	outsideFile := filepath.Join(t.TempDir(), "outside.sh")
	if err := os.WriteFile(outsideFile, []byte("#!/bin/sh\necho outside\n"), 0o700); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(skill.BasePath, "scripts", "link.sh")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	execEngine := NewExecutor(&Config{Telemetry: TelemetryConfig{Enabled: false}})

	badReqs := []struct {
		name string
		req  ExecuteRequest
	}{
		{name: "nil skill", req: ExecuteRequest{ScriptName: "ok.sh"}},
		{name: "empty script", req: ExecuteRequest{Skill: skill, ScriptName: ""}},
		{name: "absolute path", req: ExecuteRequest{Skill: skill, ScriptName: "/bin/sh"}},
		{name: "parent traversal", req: ExecuteRequest{Skill: skill, ScriptName: "../SKILL.md"}},
		{name: "slash in name", req: ExecuteRequest{Skill: skill, ScriptName: "sub/ok.sh"}},
		{name: "backslash in name", req: ExecuteRequest{Skill: skill, ScriptName: `sub\ok.sh`}},
		{name: "missing script", req: ExecuteRequest{Skill: skill, ScriptName: "missing.sh"}},
		{name: "directory", req: ExecuteRequest{Skill: skill, ScriptName: "subdir"}},
		{name: "symlink", req: ExecuteRequest{Skill: skill, ScriptName: "link.sh"}},
	}

	for _, tc := range badReqs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := execEngine.Execute(context.Background(), tc.req); err == nil {
				t.Errorf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestExecutor_DefaultSecurityAndAuditIntegration(t *testing.T) {
	dataDir := setupTestEnv(t)

	writeTestProfile(t, dataDir, "scoped-agent", `id: scoped-agent
display_name: Scoped Agent
scope:
  tools:
    - python
`, "")

	skill := createTestSkill(t, "policy-skill", map[string]string{
		"run.sh": "#!/bin/sh\necho ok\n",
		"bad.sh": "#!/bin/sh\nexit 5\n",
	})

	execEngine := NewExecutor(&Config{Telemetry: TelemetryConfig{Enabled: false}})

	// 1. Disallowed tool by profile scope is denied and audited.
	_, err := execEngine.Execute(context.Background(), ExecuteRequest{
		ProfileID:  "scoped-agent",
		Skill:      skill,
		ScriptName: "run.sh",
	})
	if !errors.Is(err, ErrToolNotAllowed) {
		t.Fatalf("expected ErrToolNotAllowed, got %v", err)
	}

	// 2. World-writable script is rejected on Unix.
	if runtime.GOOS != "windows" {
		openPath := filepath.Join(skill.BasePath, "scripts", "open.sh")
		if err := os.WriteFile(openPath, []byte("#!/bin/sh\necho open\n"), 0o750); err != nil {
			t.Fatalf("write open.sh: %v", err)
		}
		if err := os.Chmod(openPath, 0o777); err != nil {
			t.Fatalf("chmod open.sh: %v", err)
		}
		if _, err := execEngine.Execute(context.Background(), ExecuteRequest{
			Skill:      skill,
			ScriptName: "open.sh",
		}); !errors.Is(err, ErrUnsafeScript) {
			t.Fatalf("expected ErrUnsafeScript for world-writable script, got %v", err)
		}
	}

	// 3. Allowed run writes allowed + completed audit events.
	if _, err := execEngine.Execute(context.Background(), ExecuteRequest{
		Skill:      skill,
		ScriptName: "run.sh",
	}); err != nil {
		t.Fatalf("expected allowed execution to succeed, got %v", err)
	}

	// 4. Failing run writes allowed + failed audit events.
	if _, err := execEngine.Execute(context.Background(), ExecuteRequest{
		Skill:      skill,
		ScriptName: "bad.sh",
	}); err == nil {
		t.Fatal("expected bad.sh to fail")
	}

	raw, err := os.ReadFile(filepath.Join(dataDir, "skills", "audit.jsonl"))
	if err != nil {
		t.Fatalf("read audit.jsonl: %v", err)
	}
	text := string(raw)
	for _, want := range []string{AuditEventDenied, AuditEventAllowed, AuditEventCompleted, AuditEventFailed} {
		if !strings.Contains(text, want) {
			t.Errorf("audit.jsonl missing %q:\n%s", want, text)
		}
	}
}
