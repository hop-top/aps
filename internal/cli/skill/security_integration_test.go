package skill

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"hop.top/aps/internal/skills"
)

func writeSkillWithFrontmatter(t *testing.T, dataDir, profileID, skillName, extraFrontmatter string, scripts map[string]string) string {
	t.Helper()
	base := filepath.Join(dataDir, "profiles", profileID, "skills", skillName)
	if err := os.MkdirAll(filepath.Join(base, "scripts"), 0o755); err != nil {
		t.Fatalf("create skill scripts dir: %v", err)
	}
	skillMD := "---\nname: " + skillName + "\ndescription: Test skill\n" + extraFrontmatter + "---\n\nBody\n"
	if err := os.WriteFile(filepath.Join(base, "SKILL.md"), []byte(skillMD), 0o600); err != nil {
		t.Fatalf("write SKILL.md: %v", err)
	}
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(base, "scripts", name), []byte(body), 0o750); err != nil {
			t.Fatalf("write script %s: %v", name, err)
		}
	}
	return base
}

func writeProfileFiles(t *testing.T, dataDir, profileID, profileYAML, secretsEnv string) {
	t.Helper()
	profileDir := filepath.Join(dataDir, "profiles", profileID)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatalf("mkdir profile dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "profile.yaml"), []byte(profileYAML), 0o600); err != nil {
		t.Fatalf("write profile.yaml: %v", err)
	}
	if secretsEnv != "" {
		if err := os.WriteFile(filepath.Join(profileDir, "secrets.env"), []byte(secretsEnv), 0o600); err != nil {
			t.Fatalf("write secrets.env: %v", err)
		}
	}
}

func readAuditEvents(t *testing.T, dataDir string) []skills.AuditEvent {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dataDir, "skills", "audit.jsonl"))
	if err != nil {
		t.Fatalf("read audit.jsonl: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	events := make([]skills.AuditEvent, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ev skills.AuditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("unmarshal audit line %q: %v", line, err)
		}
		events = append(events, ev)
	}
	return events
}

func TestRunSkillScript_SecurityGates(t *testing.T) {
	t.Run("refuses human profile", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		writeProfileFiles(t, dataDir, "human-entry", "id: human-entry\ndisplay_name: Human\ntype: human\n", "")
		writeSkillWithFrontmatter(t, dataDir, "human-entry", "guard", "", map[string]string{
			"run.sh": "#!/bin/sh\ntouch '" + marker + "'\n",
		})

		err := runSkillScript(context.Background(), "human-entry", []string{"guard", "run.sh"}, 1, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for human profile")
		}
		if !strings.Contains(err.Error(), "human") {
			t.Fatalf("error = %v, want substring human", err)
		}
		if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("script should not have executed (stat err=%v)", statErr)
		}
		events := readAuditEvents(t, dataDir)
		if len(events) == 0 || events[len(events)-1].EventType != skills.AuditEventDenied {
			t.Fatalf("expected %s audit event, got %+v", skills.AuditEventDenied, events)
		}
	})

	t.Run("refuses container isolation profile", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		writeProfileFiles(t, dataDir, "box-agent", "id: box-agent\ndisplay_name: Box\nisolation:\n  level: container\n  container:\n    image: alpine:latest\n", "")
		writeSkillWithFrontmatter(t, dataDir, "box-agent", "guard", "", map[string]string{
			"run.sh": "#!/bin/sh\ntouch '" + marker + "'\n",
		})

		err := runSkillScript(context.Background(), "box-agent", []string{"guard", "run.sh"}, 1, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for container isolation profile")
		}
		if !errors.Is(err, skills.ErrIsolationNotEnforceable) {
			t.Fatalf("error = %v, want ErrIsolationNotEnforceable", err)
		}
		if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("script should not have executed (stat err=%v)", statErr)
		}
		events := readAuditEvents(t, dataDir)
		if len(events) == 0 || events[len(events)-1].EventType != skills.AuditEventDenied {
			t.Fatalf("expected %s audit event, got %+v", skills.AuditEventDenied, events)
		}
	})

	t.Run("refuses platform isolation profile", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		writeProfileFiles(t, dataDir, "plat-agent", "id: plat-agent\ndisplay_name: Plat\nisolation:\n  level: platform\n", "")
		writeSkillWithFrontmatter(t, dataDir, "plat-agent", "guard", "", map[string]string{
			"run.sh": "#!/bin/sh\ntouch '" + marker + "'\n",
		})

		err := runSkillScript(context.Background(), "plat-agent", []string{"guard", "run.sh"}, 1, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for platform isolation profile")
		}
		if !errors.Is(err, skills.ErrIsolationNotEnforceable) {
			t.Fatalf("error = %v, want ErrIsolationNotEnforceable", err)
		}
		if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("script should not have executed (stat err=%v)", statErr)
		}
		events := readAuditEvents(t, dataDir)
		if len(events) == 0 || events[len(events)-1].EventType != skills.AuditEventDenied {
			t.Fatalf("expected %s audit event, got %+v", skills.AuditEventDenied, events)
		}
	})

	t.Run("refuses symlinked script", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		base := writeSkillWithFrontmatter(t, dataDir, "agent", "guard", "", nil)
		target := filepath.Join(t.TempDir(), "outside.sh")
		if err := os.WriteFile(target, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o750); err != nil {
			t.Fatalf("write outside script: %v", err)
		}
		if err := os.Symlink(target, filepath.Join(base, "scripts", "link.sh")); err != nil {
			t.Fatalf("symlink script: %v", err)
		}

		err := runSkillScript(context.Background(), "agent", []string{"guard", "link.sh"}, 1, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for symlinked script")
		}
		if !errors.Is(err, skills.ErrUnsafeScript) {
			t.Fatalf("error = %v, want ErrUnsafeScript", err)
		}
		if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("script should not have executed (stat err=%v)", statErr)
		}
	})

	t.Run("refuses SUID script", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("setuid bit not applicable on Windows")
		}
		dataDir := t.TempDir()
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		base := writeSkillWithFrontmatter(t, dataDir, "agent", "guard", "", map[string]string{
			"suid.sh": "#!/bin/sh\ntouch '" + marker + "'\n",
		})
		scriptPath := filepath.Join(base, "scripts", "suid.sh")
		if err := os.Chmod(scriptPath, 0o750|os.ModeSetuid); err != nil {
			t.Skipf("filesystem does not allow setuid bit: %v", err)
		}
		info, err := os.Lstat(scriptPath)
		if err != nil {
			t.Fatalf("lstat script: %v", err)
		}
		if info.Mode()&os.ModeSetuid == 0 {
			t.Skip("setuid bit stripped by filesystem")
		}

		err = runSkillScript(context.Background(), "agent", []string{"guard", "suid.sh"}, 1, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for SUID script")
		}
		if !errors.Is(err, skills.ErrUnsafeScript) {
			t.Fatalf("error = %v, want ErrUnsafeScript", err)
		}
		if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("script should not have executed (stat err=%v)", statErr)
		}
	})

	t.Run("refuses world-writable script", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX permission bits not enforced on Windows")
		}
		dataDir := t.TempDir()
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		base := writeSkillWithFrontmatter(t, dataDir, "agent", "guard", "", map[string]string{
			"open.sh": "#!/bin/sh\ntouch '" + marker + "'\n",
		})
		if err := os.Chmod(filepath.Join(base, "scripts", "open.sh"), 0o777); err != nil {
			t.Fatalf("chmod script: %v", err)
		}

		err := runSkillScript(context.Background(), "agent", []string{"guard", "open.sh"}, 1, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for world-writable script")
		}
		if !errors.Is(err, skills.ErrUnsafeScript) {
			t.Fatalf("error = %v, want ErrUnsafeScript", err)
		}
		if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("script should not have executed (stat err=%v)", statErr)
		}
	})

	t.Run("refuses disallowed skill allowed-tools", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		writeSkillWithFrontmatter(t, dataDir, "agent", "guard", "allowed-tools: python\n", map[string]string{
			"run.sh": "#!/bin/sh\ntouch '" + marker + "'\n",
		})

		err := runSkillScript(context.Background(), "agent", []string{"guard", "run.sh"}, 1, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for disallowed skill allowed-tools")
		}
		if !errors.Is(err, skills.ErrToolNotAllowed) {
			t.Fatalf("error = %v, want ErrToolNotAllowed", err)
		}
		if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("script should not have executed (stat err=%v)", statErr)
		}
	})

	t.Run("refuses disallowed profile scope tools", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("APS_DATA_PATH", dataDir)
		marker := filepath.Join(t.TempDir(), "ran")

		writeProfileFiles(t, dataDir, "scoped-agent", "id: scoped-agent\ndisplay_name: Scoped\nscope:\n  tools:\n    - python\n", "")
		writeSkillWithFrontmatter(t, dataDir, "scoped-agent", "guard", "", map[string]string{
			"run.sh": "#!/bin/sh\ntouch '" + marker + "'\n",
		})

		err := runSkillScript(context.Background(), "scoped-agent", []string{"guard", "run.sh"}, 1, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for disallowed profile scope tools")
		}
		if !errors.Is(err, skills.ErrToolNotAllowed) {
			t.Fatalf("error = %v, want ErrToolNotAllowed", err)
		}
		if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("script should not have executed (stat err=%v)", statErr)
		}
	})
}

func TestRunSkillScript_SecretsInjectReplaceRedactAndAudit(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", dataDir)

	const secretVal = "cli-secret-token-7f6e5d4c3b2a"
	writeProfileFiles(t, dataDir, "secret-agent", "id: secret-agent\ndisplay_name: Secret Agent\n", "API_KEY="+secretVal+"\n")
	writeSkillWithFrontmatter(t, dataDir, "secret-agent", "sec-skill", "", map[string]string{
		"check.sh": `#!/bin/sh
if [ "$API_KEY" = "` + secretVal + `" ]; then
  echo "env_injected=true"
fi
if [ "$1" = "token=` + secretVal + `" ]; then
  echo "arg_replaced=true"
fi
printf 'stdout_leak=%s\n' "$API_KEY"
printf 'stderr_leak=%s\n' "$API_KEY" >&2
`,
	})

	var stdout, stderr bytes.Buffer
	err := runSkillScript(
		context.Background(),
		"secret-agent",
		[]string{"sec-skill", "check.sh", "token=${SECRET:API_KEY}"},
		1,
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if err != nil {
		t.Fatalf("runSkillScript failed: %v", err)
	}

	if !strings.Contains(stdout.String(), "env_injected=true") {
		t.Errorf("expected env secret injection; stdout=%q", stdout.String())
	}
	if !strings.Contains(stdout.String(), "arg_replaced=true") {
		t.Errorf("expected arg placeholder replacement; stdout=%q", stdout.String())
	}
	if strings.Contains(stdout.String(), secretVal) {
		t.Errorf("stdout leaked raw secret: %q", stdout.String())
	}
	if strings.Contains(stderr.String(), secretVal) {
		t.Errorf("stderr leaked raw secret: %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "[REDACTED]") || !strings.Contains(stderr.String(), "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker in stdout/stderr; stdout=%q stderr=%q", stdout.String(), stderr.String())
	}

	events := readAuditEvents(t, dataDir)
	var sawAllowed, sawCompleted bool
	for _, ev := range events {
		if ev.EventType == skills.AuditEventAllowed && ev.Protocol == "cli" && ev.IsolationLevel == "process" {
			sawAllowed = true
		}
		if ev.EventType == skills.AuditEventCompleted && ev.Protocol == "cli" && ev.IsolationLevel == "process" {
			sawCompleted = true
		}
	}
	if !sawAllowed || !sawCompleted {
		t.Fatalf("expected allowed and completed audit events, got %+v", events)
	}
}
