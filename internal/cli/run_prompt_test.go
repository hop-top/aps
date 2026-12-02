package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/core"
)

func setupRunTestEnv(t *testing.T) {
	t.Helper()
	tmpDir := t.TempDir()
	t.Setenv("APS_DATA_PATH", tmpDir)
	t.Setenv("HOME", tmpDir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "xdg"))
}

func execRunCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()

	cmd := newRunCmd()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs(args)

	err := cmd.Execute()
	return stdout.String(), err
}

func TestFlag_RunPrompt_NoShortP(t *testing.T) {
	cmd := findSubcommand(rootCmd, "run")
	require.NotNil(t, cmd, "run command not registered")

	f := cmd.LocalFlags().Lookup("prompt")
	require.NotNil(t, f, "run command missing --prompt flag")
	assert.Empty(t, f.Shorthand, "--prompt must not register a shorthand (-p belongs to global --profile)")
}

func TestRunPrompt_ArgModeDefaultAndExplicit(t *testing.T) {
	for _, mode := range []string{"", core.RunnerPromptModeArg} {
		t.Run("mode="+mode, func(t *testing.T) {
			setupRunTestEnv(t)

			p := core.Profile{
				DisplayName: "Arg Runner",
				Runner: &core.RunnerConfig{
					Command:    []string{"sh", "-c", `in=$(cat); printf "PROFILE=%s ARG=%s STDIN=%s" "$APS_PROFILE_ID" "$1" "$in"`, "_"},
					PromptMode: mode,
				},
			}
			require.NoError(t, core.CreateProfile("arg-agent", p))

			stdout, err := execRunCmd(t, "arg-agent", "--prompt", "review this diff")
			require.NoError(t, err)
			assert.Equal(t, "PROFILE=arg-agent ARG=review this diff STDIN=", stdout)
		})
	}
}

func TestRunPrompt_StdinMode(t *testing.T) {
	setupRunTestEnv(t)

	p := core.Profile{
		DisplayName: "Stdin Runner",
		Runner: &core.RunnerConfig{
			Command:    []string{"sh", "-c", `in=$(cat); printf "PROFILE=%s ARGC=%d STDIN=%s" "$APS_PROFILE_ID" "$#" "$in"`, "_"},
			PromptMode: core.RunnerPromptModeStdin,
		},
	}
	require.NoError(t, core.CreateProfile("stdin-agent", p))

	stdout, err := execRunCmd(t, "stdin-agent", "--prompt", "summarize changes")
	require.NoError(t, err)
	assert.Equal(t, "PROFILE=stdin-agent ARGC=0 STDIN=summarize changes", stdout)
}

func TestRunPrompt_RejectsBothPromptAndCommandWithExit2(t *testing.T) {
	setupRunTestEnv(t)
	require.NoError(t, core.CreateProfile("both-agent", core.Profile{
		DisplayName: "Both Agent",
		Runner: &core.RunnerConfig{
			Command: []string{"echo"},
		},
	}))

	_, err := execRunCmd(t, "both-agent", "--prompt", "hello", "--", "echo", "world")
	require.Error(t, err)

	var outErr *output.Error
	require.True(t, errors.As(err, &outErr), "expected *output.Error, got %T: %v", err, err)
	assert.Equal(t, output.CodeUsage, outErr.Code)
	assert.Equal(t, 2, outErr.ExitCode)
}

func TestRunPrompt_RejectsMissingPromptAndCommandWithExit2(t *testing.T) {
	setupRunTestEnv(t)
	require.NoError(t, core.CreateProfile("bare-agent", core.Profile{DisplayName: "Bare Agent"}))

	_, err := execRunCmd(t, "bare-agent")
	require.Error(t, err)

	var outErr *output.Error
	require.True(t, errors.As(err, &outErr), "expected *output.Error, got %T: %v", err, err)
	assert.Equal(t, output.CodeUsage, outErr.Code)
	assert.Equal(t, 2, outErr.ExitCode)
}

func TestRunPrompt_RejectsProfileWithoutRunner(t *testing.T) {
	setupRunTestEnv(t)
	require.NoError(t, core.CreateProfile("no-runner", core.Profile{DisplayName: "No Runner"}))

	_, err := execRunCmd(t, "no-runner", "--prompt", "hello")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "runner")
}

func TestRunPrompt_RejectsInvalidRunnerAtExecTime(t *testing.T) {
	setupRunTestEnv(t)
	require.NoError(t, core.CreateProfile("bad-exec-runner", core.Profile{DisplayName: "Bad Exec Runner"}))

	profilePath, err := core.GetProfilePath("bad-exec-runner")
	require.NoError(t, err)
	f, err := os.OpenFile(profilePath, os.O_APPEND|os.O_WRONLY, 0o644)
	require.NoError(t, err)
	_, err = f.WriteString("\nrunner:\n  command: [echo]\n  prompt_mode: invalid\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	_, err = execRunCmd(t, "bad-exec-runner", "--prompt", "hello")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "prompt_mode")
}

func TestRunPrompt_RejectsEmptyPromptWithExit2(t *testing.T) {
	setupRunTestEnv(t)
	require.NoError(t, core.CreateProfile("empty-prompt", core.Profile{
		DisplayName: "Empty Prompt",
		Runner: &core.RunnerConfig{
			Command: []string{"echo"},
		},
	}))

	_, err := execRunCmd(t, "empty-prompt", "--prompt", "")
	require.Error(t, err)

	var outErr *output.Error
	require.True(t, errors.As(err, &outErr), "expected *output.Error, got %T: %v", err, err)
	assert.Equal(t, output.CodeUsage, outErr.Code)
	assert.Equal(t, 2, outErr.ExitCode)
}

func TestRun_PrintEnvPreserved(t *testing.T) {
	setupRunTestEnv(t)
	require.NoError(t, core.CreateProfile("printenv-agent", core.Profile{DisplayName: "PrintEnv"}))

	stdout, err := execRunCmd(t, "printenv-agent", "--print-env", "--")
	require.NoError(t, err)
	assert.True(t, strings.Contains(stdout, "APS_PROFILE_ID\n"), "expected APS_PROFILE_ID in print-env output: %s", stdout)

	stdout, err = execRunCmd(t, "printenv-agent", "--print-env")
	require.NoError(t, err)
	assert.True(t, strings.Contains(stdout, "APS_PROFILE_ID\n"), "expected APS_PROFILE_ID in print-env output without dash: %s", stdout)
}
