package skills

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
)

func TestResourceLimitsEffective(t *testing.T) {
	tests := []struct {
		name string
		in   ResourceLimits
		want ResourceLimits
	}{
		{
			name: "zero defaults",
			in:   ResourceLimits{},
			want: ResourceLimits{
				Timeout:        DefaultExecutionTimeout,
				MaxOutputBytes: DefaultMaxOutputBytes,
			},
		},
		{
			name: "negative defaults",
			in: ResourceLimits{
				Timeout:        -10 * time.Second,
				MaxOutputBytes: -1,
			},
			want: ResourceLimits{
				Timeout:        DefaultExecutionTimeout,
				MaxOutputBytes: DefaultMaxOutputBytes,
			},
		},
		{
			name: "custom timeout only",
			in: ResourceLimits{
				Timeout: 30 * time.Second,
			},
			want: ResourceLimits{
				Timeout:        30 * time.Second,
				MaxOutputBytes: DefaultMaxOutputBytes,
			},
		},
		{
			name: "custom output bytes only",
			in: ResourceLimits{
				MaxOutputBytes: 4096,
			},
			want: ResourceLimits{
				Timeout:        DefaultExecutionTimeout,
				MaxOutputBytes: 4096,
			},
		},
		{
			name: "all custom",
			in: ResourceLimits{
				Timeout:        45 * time.Second,
				MaxOutputBytes: 1024 * 1024,
			},
			want: ResourceLimits{
				Timeout:        45 * time.Second,
				MaxOutputBytes: 1024 * 1024,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.in.Effective())
		})
	}
}

func TestLoadOptionalProfile(t *testing.T) {
	t.Run("empty profile ID returns nil", func(t *testing.T) {
		p, err := LoadOptionalProfile("")
		require.NoError(t, err)
		assert.Nil(t, p)
	})

	t.Run("missing profile returns nil", func(t *testing.T) {
		t.Setenv("XDG_DATA_HOME", t.TempDir())

		p, err := LoadOptionalProfile("nonexistent-profile")
		require.NoError(t, err)
		assert.Nil(t, p)
	})

	t.Run("existing valid profile loads", func(t *testing.T) {
		xdgDir := t.TempDir()
		t.Setenv("XDG_DATA_HOME", xdgDir)

		profilePath, err := core.GetProfilePath("worker")
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(profilePath), 0o700))

		content := "id: worker\ndisplay_name: Worker\nisolation:\n  level: process\nscope:\n  tools:\n    - bash\n"
		require.NoError(t, os.WriteFile(profilePath, []byte(content), 0o600))

		p, err := LoadOptionalProfile("worker")
		require.NoError(t, err)
		require.NotNil(t, p)
		assert.Equal(t, "worker", p.ID)
		require.NotNil(t, p.Scope)
		assert.Equal(t, []string{"bash"}, p.Scope.Tools)
	})

	t.Run("corrupt profile YAML fails closed", func(t *testing.T) {
		xdgDir := t.TempDir()
		t.Setenv("XDG_DATA_HOME", xdgDir)

		profilePath, err := core.GetProfilePath("broken")
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(profilePath), 0o700))
		require.NoError(t, os.WriteFile(profilePath, []byte(":\n\t[invalid yaml"), 0o600))

		p, err := LoadOptionalProfile("broken")
		require.Error(t, err)
		assert.Nil(t, p)
	})

	t.Run("profile ID mismatch fails closed", func(t *testing.T) {
		xdgDir := t.TempDir()
		t.Setenv("XDG_DATA_HOME", xdgDir)

		profilePath, err := core.GetProfilePath("expected")
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(profilePath), 0o700))
		require.NoError(t, os.WriteFile(profilePath, []byte("id: other\n"), 0o600))

		p, err := LoadOptionalProfile("expected")
		require.Error(t, err)
		assert.Nil(t, p)
	})

	t.Run("non-not-exist stat error fails closed", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("ENOTDIR stat check is Unix-specific")
		}
		xdgDir := t.TempDir()
		t.Setenv("XDG_DATA_HOME", xdgDir)

		profilePath, err := core.GetProfilePath("blocked")
		require.NoError(t, err)
		// Create a regular file at the profile directory path so stat(profile.yaml) returns ENOTDIR.
		profileDir := filepath.Dir(profilePath)
		require.NoError(t, os.MkdirAll(filepath.Dir(profileDir), 0o700))
		require.NoError(t, os.WriteFile(profileDir, []byte("not a dir"), 0o600))

		p, err := LoadOptionalProfile("blocked")
		require.Error(t, err)
		assert.Nil(t, p)
	})
}

func TestEnforceIsolationGate(t *testing.T) {
	t.Run("nil profile and nil skill defaults to process", func(t *testing.T) {
		level, err := EnforceIsolationGate(nil, nil)
		require.NoError(t, err)
		assert.Equal(t, core.IsolationProcess, level)
	})

	t.Run("agent process profile and plain skill allowed", func(t *testing.T) {
		profile := &core.Profile{
			ID:        "agent-1",
			Type:      core.ProfileTypeAgent,
			Isolation: core.IsolationConfig{Level: core.IsolationProcess},
		}
		skill := &Skill{
			Name:     "helper",
			Metadata: map[string]string{"isolation": " process "},
		}

		level, err := EnforceIsolationGate(profile, skill)
		require.NoError(t, err)
		assert.Equal(t, core.IsolationProcess, level)
	})

	t.Run("human profile rejected", func(t *testing.T) {
		profile := &core.Profile{
			ID:   "human-1",
			Type: core.ProfileTypeHuman,
		}

		_, err := EnforceIsolationGate(profile, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "human")
	})

	t.Run("profile platform isolation rejected", func(t *testing.T) {
		profile := &core.Profile{
			ID:        "sandboxed",
			Isolation: core.IsolationConfig{Level: core.IsolationPlatform},
		}

		_, err := EnforceIsolationGate(profile, nil)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrIsolationNotEnforceable)
		assert.Contains(t, err.Error(), "platform")
	})

	t.Run("profile container isolation rejected", func(t *testing.T) {
		profile := &core.Profile{
			ID:        "boxed",
			Isolation: core.IsolationConfig{Level: core.IsolationContainer},
		}

		_, err := EnforceIsolationGate(profile, nil)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrIsolationNotEnforceable)
		assert.Contains(t, err.Error(), "container")
	})

	t.Run("skill requiring container isolation rejected", func(t *testing.T) {
		skill := &Skill{
			Name:     "untrusted-tool",
			Metadata: map[string]string{"isolation": "container"},
		}

		_, err := EnforceIsolationGate(nil, skill)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrIsolationNotEnforceable)
		assert.Contains(t, err.Error(), "untrusted-tool")
		assert.Contains(t, err.Error(), "container")
	})

	t.Run("skill requiring platform isolation rejected", func(t *testing.T) {
		skill := &Skill{
			Name:     "net-tool",
			Metadata: map[string]string{"isolation": "platform"},
		}

		_, err := EnforceIsolationGate(nil, skill)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrIsolationNotEnforceable)
		assert.Contains(t, err.Error(), "net-tool")
		assert.Contains(t, err.Error(), "platform")
	})
}

func TestValidateScriptName(t *testing.T) {
	valid := []string{
		"run.sh",
		"analyze.py",
		"build_v2-beta.js",
		"script",
	}
	for _, name := range valid {
		t.Run("valid/"+name, func(t *testing.T) {
			require.NoError(t, ValidateScriptName(name))
		})
	}

	invalid := []string{
		"",
		"   ",
		".",
		"..",
		"/bin/sh",
		"sub/run.sh",
		`sub\run.sh`,
		"../escape.sh",
		"./run.sh",
		"a/../run.sh",
		"run.sh/",
	}
	for _, name := range invalid {
		t.Run("invalid/"+name, func(t *testing.T) {
			err := ValidateScriptName(name)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrUnsafeScript)
		})
	}
}

func TestValidateScriptFile(t *testing.T) {
	setupSkill := func(t *testing.T) (*Skill, string) {
		t.Helper()
		baseDir := t.TempDir()
		scriptsDir := filepath.Join(baseDir, "scripts")
		require.NoError(t, os.MkdirAll(scriptsDir, 0o750))
		return &Skill{Name: "demo", BasePath: baseDir}, scriptsDir
	}

	t.Run("nil skill rejected", func(t *testing.T) {
		_, err := ValidateScriptFile(nil, "run.sh")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUnsafeScript)
	})

	t.Run("invalid script name rejected", func(t *testing.T) {
		skill, _ := setupSkill(t)
		_, err := ValidateScriptFile(skill, "../run.sh")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUnsafeScript)
	})

	t.Run("missing script wraps os.ErrNotExist", func(t *testing.T) {
		skill, _ := setupSkill(t)
		_, err := ValidateScriptFile(skill, "missing.sh")
		require.Error(t, err)
		assert.ErrorIs(t, err, os.ErrNotExist)
	})

	t.Run("valid regular script succeeds", func(t *testing.T) {
		skill, scriptsDir := setupSkill(t)
		scriptPath := filepath.Join(scriptsDir, "run.sh")
		require.NoError(t, os.WriteFile(scriptPath, []byte("#!/bin/sh\necho ok\n"), 0o750))

		got, err := ValidateScriptFile(skill, "run.sh")
		require.NoError(t, err)
		want, err := filepath.Abs(scriptPath)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	})

	t.Run("directory rejected", func(t *testing.T) {
		skill, scriptsDir := setupSkill(t)
		require.NoError(t, os.Mkdir(filepath.Join(scriptsDir, "subdir"), 0o750))

		_, err := ValidateScriptFile(skill, "subdir")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUnsafeScript)
	})

	t.Run("symlink rejected", func(t *testing.T) {
		skill, scriptsDir := setupSkill(t)
		target := filepath.Join(t.TempDir(), "real.sh")
		require.NoError(t, os.WriteFile(target, []byte("#!/bin/sh\n"), 0o750))
		link := filepath.Join(scriptsDir, "link.sh")
		require.NoError(t, os.Symlink(target, link))

		_, err := ValidateScriptFile(skill, "link.sh")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUnsafeScript)
	})

	t.Run("world-writable script rejected on unix", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX permission bits not enforced on Windows")
		}
		skill, scriptsDir := setupSkill(t)
		scriptPath := filepath.Join(scriptsDir, "open.sh")
		require.NoError(t, os.WriteFile(scriptPath, []byte("#!/bin/sh\n"), 0o750))
		require.NoError(t, os.Chmod(scriptPath, 0o777))

		_, err := ValidateScriptFile(skill, "open.sh")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUnsafeScript)
	})

	t.Run("setuid script rejected on unix", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("setuid bit not applicable on Windows")
		}
		skill, scriptsDir := setupSkill(t)
		scriptPath := filepath.Join(scriptsDir, "suid.sh")
		require.NoError(t, os.WriteFile(scriptPath, []byte("#!/bin/sh\n"), 0o750))
		if err := os.Chmod(scriptPath, 0o750|os.ModeSetuid); err != nil {
			t.Skipf("filesystem does not allow setuid bit: %v", err)
		}
		info, err := os.Lstat(scriptPath)
		require.NoError(t, err)
		if info.Mode()&os.ModeSetuid == 0 {
			t.Skip("setuid bit stripped by filesystem")
		}

		_, err = ValidateScriptFile(skill, "suid.sh")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUnsafeScript)
	})

	t.Run("setgid script rejected on unix", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("setgid bit not applicable on Windows")
		}
		skill, scriptsDir := setupSkill(t)
		scriptPath := filepath.Join(scriptsDir, "sgid.sh")
		require.NoError(t, os.WriteFile(scriptPath, []byte("#!/bin/sh\n"), 0o750))
		if err := os.Chmod(scriptPath, 0o750|os.ModeSetgid); err != nil {
			t.Skipf("filesystem does not allow setgid bit: %v", err)
		}
		info, err := os.Lstat(scriptPath)
		require.NoError(t, err)
		if info.Mode()&os.ModeSetgid == 0 {
			t.Skip("setgid bit stripped by filesystem")
		}

		_, err = ValidateScriptFile(skill, "sgid.sh")
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUnsafeScript)
	})
}

func TestParseAllowedTools(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "empty",
			raw:  "",
			want: nil,
		},
		{
			name: "whitespace and commas only",
			raw:  "  , , \t\n ",
			want: nil,
		},
		{
			name: "space separated with filters",
			raw:  "Bash(git:*) Read Write",
			want: []string{"bash", "read", "write"},
		},
		{
			name: "comma separated with dedupe and case folding",
			raw:  "Bash(git:*), BASH, python3(run.py), Python3, node",
			want: []string{"bash", "python3", "node"},
		},
		{
			name: "spaces and commas inside filter parens",
			raw:  "Bash(git status, ls -la) Read",
			want: []string{"bash", "read"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ParseAllowedTools(tc.raw))
		})
	}
}

func TestCheckAllowedTools(t *testing.T) {
	tests := []struct {
		name            string
		skill           *Skill
		profile         *core.Profile
		resolvedProgram string
		scriptName      string
		wantErr         error
	}{
		{
			name:            "nil skill and profile allows",
			resolvedProgram: "/bin/sh",
			scriptName:      "run.sh",
		},
		{
			name:            "empty skill allowed-tools allows",
			skill:           &Skill{Name: "open"},
			resolvedProgram: "/usr/bin/python3",
			scriptName:      "run.py",
		},
		{
			name:            "sh matches bash filter",
			skill:           &Skill{Name: "s", AllowedTools: "Bash(git:*)"},
			resolvedProgram: "/bin/sh",
			scriptName:      "run.sh",
		},
		{
			name:            "bash.exe matches sh",
			skill:           &Skill{Name: "s", AllowedTools: "sh"},
			resolvedProgram: "bash.exe",
			scriptName:      "run.sh",
		},
		{
			name:            "python3 matches python",
			skill:           &Skill{Name: "s", AllowedTools: "python"},
			resolvedProgram: "/usr/bin/python3",
			scriptName:      "calc.py",
		},
		{
			name:            "py.exe matches python3",
			skill:           &Skill{Name: "s", AllowedTools: "python3"},
			resolvedProgram: "py.exe",
			scriptName:      "calc.py",
		},
		{
			name:            "node matches node",
			skill:           &Skill{Name: "s", AllowedTools: "node"},
			resolvedProgram: "/usr/local/bin/node",
			scriptName:      "index.js",
		},
		{
			name:            "script name matches allowed token",
			skill:           &Skill{Name: "s", AllowedTools: "deploy.sh"},
			resolvedProgram: "/bin/sh",
			scriptName:      "deploy.sh",
		},
		{
			name:            "program disallowed by skill",
			skill:           &Skill{Name: "s", AllowedTools: "Bash(git:*)"},
			resolvedProgram: "/usr/bin/python3",
			scriptName:      "run.py",
			wantErr:         ErrToolNotAllowed,
		},
		{
			name:            "profile wildcard allows unrestricted skill",
			skill:           &Skill{Name: "s"},
			profile:         &core.Profile{ID: "p", Scope: &core.ScopeConfig{Tools: []string{"*"}}},
			resolvedProgram: "/usr/local/bin/node",
			scriptName:      "run.js",
		},
		{
			name:            "profile wildcard still respects skill restriction",
			skill:           &Skill{Name: "s", AllowedTools: "bash"},
			profile:         &core.Profile{ID: "p", Scope: &core.ScopeConfig{Tools: []string{"*"}}},
			resolvedProgram: "/usr/bin/python3",
			scriptName:      "run.py",
			wantErr:         ErrToolNotAllowed,
		},
		{
			name:            "profile scope allows matching program",
			skill:           &Skill{Name: "s"},
			profile:         &core.Profile{ID: "p", Scope: &core.ScopeConfig{Tools: []string{"bash", "python"}}},
			resolvedProgram: "/usr/bin/python3",
			scriptName:      "run.py",
		},
		{
			name:            "profile scope rejects unlisted program",
			skill:           &Skill{Name: "s"},
			profile:         &core.Profile{ID: "p", Scope: &core.ScopeConfig{Tools: []string{"bash"}}},
			resolvedProgram: "/usr/local/bin/node",
			scriptName:      "run.js",
			wantErr:         ErrToolNotAllowed,
		},
		{
			name:            "profile scope rejects skill declaring extra disallowed tool",
			skill:           &Skill{Name: "s", AllowedTools: "bash, node"},
			profile:         &core.Profile{ID: "p", Scope: &core.ScopeConfig{Tools: []string{"bash"}}},
			resolvedProgram: "/bin/sh",
			scriptName:      "run.sh",
			wantErr:         ErrToolNotAllowed,
		},
		{
			name:            "profile scope allows when all skill tools permitted",
			skill:           &Skill{Name: "s", AllowedTools: "Bash(git:*), python3"},
			profile:         &core.Profile{ID: "p", Scope: &core.ScopeConfig{Tools: []string{"sh", "python"}}},
			resolvedProgram: "/bin/bash",
			scriptName:      "run.sh",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckAllowedTools(tc.skill, tc.profile, tc.resolvedProgram, tc.scriptName)
			if tc.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestRedactSecrets(t *testing.T) {
	t.Run("no secrets leaves text unchanged", func(t *testing.T) {
		assert.Equal(t, "hello world", RedactSecrets("hello world", nil))
		assert.Equal(t, "hello world", RedactSecrets("hello world", []string{"", ""}))
	})

	t.Run("longest secret redacted first without partial leak", func(t *testing.T) {
		secrets := []string{"tok", "tok-super-secret-value", ""}
		origOrder := append([]string(nil), secrets...)

		got := RedactSecrets("auth=tok-super-secret-value and short=tok", secrets)
		assert.Equal(t, "auth=[REDACTED] and short=[REDACTED]", got)
		assert.Equal(t, origOrder, secrets, "caller slice must not be mutated")
	})
}

func TestSanitizeExecError(t *testing.T) {
	t.Run("nil returns nil", func(t *testing.T) {
		assert.NoError(t, SanitizeExecError(nil, []string{"secret"}))
	})

	t.Run("plain error scrubbed", func(t *testing.T) {
		err := errors.New("request failed with token=super-secret-123")
		got := SanitizeExecError(err, []string{"super-secret-123"})
		require.Error(t, got)
		assert.NotContains(t, got.Error(), "super-secret-123")
		assert.Contains(t, got.Error(), "[REDACTED]")
	})

	t.Run("direct ExitError preserved and stderr scrubbed", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("sh command is Unix-specific")
		}
		secret := "my-secret-value-999"
		cmd := exec.CommandContext(t.Context(), "sh", "-c", "echo "+secret+" >&2; exit 7")
		_, rawErr := cmd.Output()
		require.Error(t, rawErr)

		got := SanitizeExecError(rawErr, []string{secret})
		require.Error(t, got)
		assert.NotContains(t, got.Error(), secret)
		assert.Contains(t, got.Error(), "7")

		var exitErr *exec.ExitError
		require.ErrorAs(t, got, &exitErr)
		assert.Equal(t, 7, exitErr.ExitCode())
		assert.NotContains(t, string(exitErr.Stderr), secret)
		assert.Contains(t, string(exitErr.Stderr), "[REDACTED]")
	})

	t.Run("wrapped ExitError preserved and outer message scrubbed", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("sh command is Unix-specific")
		}
		secret := "wrapped-secret-42"
		cmd := exec.CommandContext(t.Context(), "sh", "-c", "echo "+secret+" >&2; exit 3")
		_, rawErr := cmd.Output()
		require.Error(t, rawErr)

		wrapped := fmt.Errorf("skill failed with %s: %w", secret, rawErr)
		got := SanitizeExecError(wrapped, []string{secret})
		require.Error(t, got)
		assert.NotContains(t, got.Error(), secret)
		assert.Contains(t, got.Error(), "[REDACTED]")
		assert.Contains(t, got.Error(), "3")

		var exitErr *exec.ExitError
		require.ErrorAs(t, got, &exitErr)
		assert.Equal(t, 3, exitErr.ExitCode())
		assert.NotContains(t, string(exitErr.Stderr), secret)
		assert.False(t, strings.Contains(errors.Unwrap(got).Error(), secret))
	})
}
