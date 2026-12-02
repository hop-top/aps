package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"
	"hop.top/kit/go/console/progress"

	"hop.top/aps/internal/core"
)

var runCmd = newRunCmd()

func newRunCmd() *cobra.Command {
	var (
		envOverrides []string
		envFiles     []string
		printEnv     bool
		prompt       string
	)

	cmd := &cobra.Command{
		Use:   "run [profile] [--prompt <text> | -- <command> [args...]]",
		Short: "Run a command in a profile context",
		Long: `Spawn an external command under the named profile's resolved
environment (secrets, bundle env vars, profile-scoped settings).
Pass "-- <command> [args...]" to run an explicit command, or pass
"--prompt <text>" to invoke the profile's declarative runner
(delivering the prompt as the final argument by default, or on
stdin when runner.prompt_mode is "stdin"). "--prompt" and
"-- <command>" are mutually exclusive.

A progress envelope (exec start + exit) is written to stderr; the
child's stdout passes through on stdout. Use --quiet to drop the
envelope, and keep the two streams separate (no 2>&1) when parsing.

Secrets the child prints are redacted by default when its output is
not a terminal (pipes, files). Redaction is boundary-safe and leaves
binary data untouched, but its pattern rules can still rewrite
benign text. Machine callers that need byte-exact output pass
--no-redact (or APS_DEBUG_NO_REDACT=1) and take responsibility for
any secret in the child's output. The child's exit code is
propagated as the aps exit code on failure.

Mutating: spawns an opaque subprocess whose side effects aps cannot
enumerate; idempotency is conditional on the spawned command.
--dry-run is opted out because previewing a third-party binary
without invoking it is impossible.`,
		Args: cobra.MinimumNArgs(1), // At least profile
		RunE: func(cmd *cobra.Command, args []string) error {
			profileID := args[0]
			dashIdx := cmd.ArgsLenAtDash()
			promptSet := cmd.Flags().Changed("prompt")

			if promptSet && dashIdx != -1 {
				return &output.Error{
					Code:     output.CodeUsage,
					Message:  "cannot combine --prompt with '-- <command>'",
					ExitCode: 2,
				}
			}
			if dashIdx == -1 && len(args) > 1 {
				return &output.Error{
					Code:     output.CodeUsage,
					Message:  "missing '--' separator\nUsage: aps run <profile> -- <command> [args...]\n       aps run <profile> --prompt <text>",
					ExitCode: 2,
				}
			}

			overrides, err := core.BuildOverrideEnv(envFiles, envOverrides)
			if err != nil {
				return &output.Error{
					Code:     output.CodeGeneric,
					Message:  err.Error(),
					ExitCode: 2,
				}
			}

			if printEnv {
				return printRunEnvKeys(cmd, profileID, overrides)
			}

			commandName, commandRest, stdin, useRunner, err := resolveRunTarget(profileID, args, dashIdx, promptSet, prompt)
			if err != nil {
				return err
			}

			// Structured progress envelope: the user-supplied subprocess is opaque;
			// emit exec start + exit ok/fail so callers reading the JSONL stream see
			// a uniform progress contract without touching the child's stdio.
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			r := progress.FromContext(ctx)
			r.Emit(ctx, progress.Event{Phase: "exec", Item: commandName})

			var runErr error
			if useRunner {
				runErr = core.RunCommandWithIO(ctx, profileID, commandName, commandRest, overrides, stdin, cmd.OutOrStdout(), cmd.ErrOrStderr())
			} else {
				runErr = core.RunCommand(profileID, commandName, commandRest, overrides)
			}
			if runErr != nil {
				okFalse := false
				r.Emit(ctx, progress.Event{Phase: "exit", Item: commandName, OK: &okFalse})
				var exitErr *exec.ExitError
				if errors.As(runErr, &exitErr) {
					return &output.Error{
						Code:     output.CodeGeneric,
						Message:  fmt.Sprintf("running command: %v", runErr),
						ExitCode: exitErr.ExitCode(),
					}
				}
				return fmt.Errorf("running command: %w", runErr)
			}
			okTrue := true
			r.Emit(ctx, progress.Event{Phase: "exit", Item: commandName, OK: &okTrue})
			return nil
		},
	}

	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)
	kitcli.SetTopLevelVerb(cmd)
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "run spawns an opaque subprocess in the named profile context; the spawned process owns its side effects and aps cannot preview a third-party binary without invoking it."); err != nil {
		panic(err)
	}
	cmd.Flags().StringArrayVar(&envOverrides, "env", nil, "Set KEY=VALUE in the child env; repeatable; later --env wins for duplicate keys")
	cmd.Flags().StringSliceVar(&envFiles, "env-file", nil, "Read KEY=VALUE entries from a dotenv-style file; repeatable; later files win for duplicate keys")
	cmd.Flags().BoolVar(&printEnv, "print-env", false, "Print the variable names (no values) the child would receive, then exit without running it")
	cmd.Flags().StringVar(&prompt, "prompt", "", "Send a prompt to the profile's configured runner instead of '-- <command>'")
	return cmd
}

func printRunEnvKeys(cmd *cobra.Command, profileID string, overrides []string) error {
	keys, err := core.ResolveRunEnvKeys(profileID, overrides)
	if err != nil {
		return fmt.Errorf("resolving run env: %w", err)
	}
	for _, k := range keys {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), k); err != nil {
			return fmt.Errorf("printing env key: %w", err)
		}
	}
	return nil
}

func resolveRunTarget(profileID string, args []string, dashIdx int, promptSet bool, prompt string) (commandName string, commandRest []string, stdin io.Reader, useRunner bool, err error) {
	if dashIdx != -1 {
		commandArgs := args[dashIdx:]
		if len(commandArgs) == 0 {
			return "", nil, nil, false, &output.Error{
				Code:     output.CodeUsage,
				Message:  "no command specified",
				ExitCode: 2,
			}
		}
		return commandArgs[0], commandArgs[1:], nil, false, nil
	}

	if !promptSet {
		return "", nil, nil, false, &output.Error{
			Code:     output.CodeUsage,
			Message:  "missing '--' separator or --prompt\nUsage: aps run <profile> -- <command> [args...]\n       aps run <profile> --prompt <text>",
			ExitCode: 2,
		}
	}
	if prompt == "" {
		return "", nil, nil, false, &output.Error{
			Code:     output.CodeUsage,
			Message:  "--prompt cannot be empty",
			ExitCode: 2,
		}
	}

	profile, loadErr := core.LoadProfile(profileID)
	if loadErr != nil {
		return "", nil, nil, false, fmt.Errorf("loading profile %s: %w", profileID, loadErr)
	}
	if runErr := profile.EnsureRunnable(); runErr != nil {
		return "", nil, nil, false, fmt.Errorf("running profile %s: %w", profileID, runErr)
	}
	if profile.Runner == nil {
		return "", nil, nil, false, fmt.Errorf("profile %q has no runner configured", profileID)
	}
	if valErr := profile.ValidateRunner(); valErr != nil {
		return "", nil, nil, false, fmt.Errorf("invalid runner for profile %s: %w", profileID, valErr)
	}

	cmdName := profile.Runner.Command[0]
	cmdRest := append([]string(nil), profile.Runner.Command[1:]...)
	if profile.Runner.EffectivePromptMode() == core.RunnerPromptModeStdin {
		return cmdName, cmdRest, strings.NewReader(prompt), true, nil
	}
	cmdRest = append(cmdRest, prompt)
	return cmdName, cmdRest, nil, true, nil
}

func init() {
	rootCmd.AddCommand(runCmd)
}
