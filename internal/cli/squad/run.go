package squad

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"hop.top/aps/internal/atomicfile"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"
)

const (
	flagRunPrompt      = "prompt"
	flagRunMembers     = "members"
	flagRunOut         = "out"
	flagRunConcurrency = "concurrency"
	flagRunEnv         = "env"
	flagRunEnvFile     = "env-file"
)

type seatResult struct {
	ProfileID  string   `json:"profile_id"        yaml:"profile_id"`
	Command    []string `json:"command,omitempty" yaml:"command,omitempty"`
	ExitCode   int      `json:"exit_code"         yaml:"exit_code"`
	Stdout     string   `json:"stdout,omitempty"  yaml:"stdout,omitempty"`
	Stderr     string   `json:"stderr,omitempty"  yaml:"stderr,omitempty"`
	Error      string   `json:"error,omitempty"   yaml:"error,omitempty"`
	DurationMS int64    `json:"duration_ms"       yaml:"duration_ms"`
}

type squadRunReport struct {
	Squad   string       `json:"squad"             yaml:"squad"`
	DryRun  bool         `json:"dry_run,omitempty" yaml:"dry_run,omitempty"`
	Results []seatResult `json:"results"           yaml:"results"`
}

type runInputs struct {
	squadID      string
	prompt       string
	promptSet    bool
	members      []string
	outDir       string
	concurrency  int
	envOverrides []string
	envFiles     []string
	explicitCmd  []string
	dryRun       bool
}

type resolvedSeat struct {
	commandName string
	commandArgs []string
	useStdin    bool
}

func (r resolvedSeat) fullCommand() []string {
	out := make([]string, 0, 1+len(r.commandArgs))
	out = append(out, r.commandName)
	out = append(out, r.commandArgs...)
	return out
}

func newRunCmd() *cobra.Command {
	var in runInputs

	cmd := &cobra.Command{
		Use:   "run <squad> [--prompt <text>|-] [-- <command> [args...]]",
		Short: "Run a command or prompt across squad members in parallel",
		Long: `Execute an isolated command or prompt concurrently across the members
of a squad, capturing each member's stdout and stderr independently.

Pass "--prompt <text>" (or "--prompt -" to read stdin once before
fan-out) to invoke each member's configured profile runner. Pass
"-- <command> [args...]" to run an explicit command under every
targeted member's resolved profile environment; when both "--prompt"
and "-- <command>" are supplied, the prompt is appended as the final
argument.

Use "--members <csv>" to target a subset of the squad's members and
"--concurrency <n>" to bound parallel subprocesses (0 defaults to all
targeted members). Use "--out <dir>" to write per-seat "<id>.md"
(stdout) and "<id>.err" (stderr when non-empty) files after validating
each member ID. Use "--env" and "--env-file" to inject child
environment overrides matching "aps run".

Pass the global "--dry-run" flag to resolve and print each member's
planned command without spawning subprocesses or creating "--out".

All targeted seats run to completion without aborting siblings on
failure and are reported in deterministic squad member order. The
command respects the global "--format" flag (json, yaml, or markdown
text by default) and exits non-zero after printing all seats if any
seat fails.

Local side effects: spawns subprocesses under each member's profile
context and optionally writes files under "--out". Idempotency is
conditional on the commands invoked.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := in
			req.dryRun = globals.DryRun()
			return runSquadCommand(cmd, args, req)
		},
	}

	cmd.Flags().StringVar(&in.prompt, flagRunPrompt, "", "Prompt text to send to each member (use '-' to read from stdin once)")
	cmd.Flags().StringSliceVar(&in.members, flagRunMembers, nil, "Comma-separated subset of squad member profile IDs to run")
	cmd.Flags().StringVar(&in.outDir, flagRunOut, "", "Directory to write per-seat <profile_id>.md and <profile_id>.err files")
	cmd.Flags().IntVar(&in.concurrency, flagRunConcurrency, 0, "Maximum concurrent seats (0 defaults to all targeted members)")
	cmd.Flags().StringArrayVar(&in.envOverrides, flagRunEnv, nil, "Set KEY=VALUE in each child env; repeatable; later --env wins for duplicate keys")
	cmd.Flags().StringSliceVar(&in.envFiles, flagRunEnvFile, nil, "Read KEY=VALUE entries from a dotenv-style file; repeatable; later files win for duplicate keys")

	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)

	return cmd
}

func usageError(msg, fix string) error {
	return &output.Error{
		Code:         output.CodeUsage,
		Message:      msg,
		SuggestedFix: fix,
		ExitCode:     2,
	}
}

func parseRunArgs(cmd *cobra.Command, args []string, in *runInputs) error {
	dashIdx := cmd.ArgsLenAtDash()
	if dashIdx == 0 {
		return usageError(
			"squad ID is required before '--'",
			"Usage: aps squad run <squad> [--prompt <text>|-] [-- <command> [args...]]",
		)
	}
	if dashIdx > 1 || (dashIdx == -1 && len(args) > 1) {
		return usageError(
			"unexpected positional arguments before '--'",
			"Usage: aps squad run <squad> [--prompt <text>|-] [-- <command> [args...]]",
		)
	}

	in.squadID = args[0]
	if dashIdx != -1 {
		explicit := args[dashIdx:]
		if len(explicit) == 0 || strings.TrimSpace(explicit[0]) == "" {
			return usageError(
				"no command specified after '--'",
				"pass a command after '--', e.g. aps squad run <squad> -- echo hello",
			)
		}
		in.explicitCmd = explicit
	}

	if in.concurrency < 0 {
		return usageError(
			fmt.Sprintf("invalid --concurrency %d: must be >= 0", in.concurrency),
			"pass 0 (all targeted members) or a positive integer",
		)
	}

	in.promptSet = cmd.Flags().Changed(flagRunPrompt)
	if !in.promptSet && len(in.explicitCmd) == 0 {
		return usageError(
			"either --prompt or '-- <command>' is required",
			"pass --prompt <text> (or --prompt -) to use each member's runner, or -- <command> [args...]",
		)
	}
	if in.promptSet && in.prompt == "" {
		return usageError(
			"--prompt cannot be empty",
			"pass non-empty prompt text or '-' to read from stdin",
		)
	}
	return nil
}

func runSquadCommand(cmd *cobra.Command, args []string, in runInputs) error {
	if err := parseRunArgs(cmd, args, &in); err != nil {
		return err
	}

	overrides, err := core.BuildOverrideEnv(in.envFiles, in.envOverrides)
	if err != nil {
		return usageError(err.Error(), "check --env KEY=VALUE and --env-file paths")
	}

	resolved, err := defaultManager.Resolve(in.squadID)
	if err != nil {
		return fmt.Errorf("load squad %q: %w", in.squadID, err)
	}

	targets, err := selectRunMembers(resolved.EffectiveMembers, in.members)
	if err != nil {
		return err
	}

	if in.promptSet && in.prompt == "-" {
		data, readErr := io.ReadAll(cmd.InOrStdin())
		if readErr != nil {
			return fmt.Errorf("read prompt from stdin: %w", readErr)
		}
		in.prompt = string(data)
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}

	var results []seatResult
	if in.dryRun {
		results = planSeats(targets, in.explicitCmd, in.promptSet, in.prompt)
	} else {
		results = executeSeatsParallel(ctx, targets, in.concurrency, in.explicitCmd, in.promptSet, in.prompt, overrides)
		writeSeatOutputs(in.outDir, results)
	}

	report := squadRunReport{
		Squad:   resolved.CanonicalID,
		DryRun:  in.dryRun,
		Results: results,
	}
	if err := renderRunReport(cmd.OutOrStdout(), formatOf(cmd), report); err != nil {
		return err
	}

	failed := 0
	for _, res := range results {
		if res.ExitCode != 0 || res.Error != "" {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d/%d squad seats failed", failed, len(results))
	}
	return nil
}

func selectRunMembers(squadMembers, requested []string) ([]string, error) {
	if len(requested) == 0 {
		out := make([]string, len(squadMembers))
		copy(out, squadMembers)
		return out, nil
	}

	inSquad := make(map[string]struct{}, len(squadMembers))
	for _, m := range squadMembers {
		inSquad[m] = struct{}{}
	}

	want := make(map[string]struct{}, len(requested))
	for _, raw := range requested {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, usageError("empty member ID in --members", "pass comma-separated squad member IDs")
		}
		if _, ok := inSquad[id]; !ok {
			return nil, usageError(
				fmt.Sprintf("unknown member %q: not a member of squad", id),
				"pass only profile IDs belonging to the squad",
			)
		}
		want[id] = struct{}{}
	}

	targets := make([]string, 0, len(want))
	for _, m := range squadMembers {
		if _, ok := want[m]; ok {
			targets = append(targets, m)
		}
	}
	return targets, nil
}

func resolveSeatCommand(profileID string, explicitCmd []string, promptSet bool, prompt string) (resolvedSeat, error) {
	if err := core.ValidateProfileID(profileID); err != nil {
		return resolvedSeat{}, fmt.Errorf("invalid profile ID %q: %w", profileID, err)
	}
	profile, err := core.LoadProfile(profileID)
	if err != nil {
		return resolvedSeat{}, fmt.Errorf("load profile %q: %w", profileID, err)
	}
	if err := profile.EnsureRunnable(); err != nil {
		return resolvedSeat{}, fmt.Errorf("profile %q not runnable: %w", profileID, err)
	}
	if err := profile.EnsureIsolationEnforceable(); err != nil {
		return resolvedSeat{}, fmt.Errorf("profile %q isolation: %w", profileID, err)
	}

	if len(explicitCmd) > 0 {
		args := make([]string, len(explicitCmd)-1, len(explicitCmd))
		copy(args, explicitCmd[1:])
		if promptSet {
			args = append(args, prompt)
		}
		return resolvedSeat{
			commandName: explicitCmd[0],
			commandArgs: args,
		}, nil
	}

	if profile.Runner == nil {
		return resolvedSeat{}, fmt.Errorf("profile %q has no runner configured", profileID)
	}
	if err := profile.ValidateRunner(); err != nil {
		return resolvedSeat{}, fmt.Errorf("invalid runner for profile %q: %w", profileID, err)
	}

	cmdName := profile.Runner.Command[0]
	cmdArgs := make([]string, len(profile.Runner.Command)-1, len(profile.Runner.Command))
	copy(cmdArgs, profile.Runner.Command[1:])
	if profile.Runner.EffectivePromptMode() == core.RunnerPromptModeStdin {
		return resolvedSeat{
			commandName: cmdName,
			commandArgs: cmdArgs,
			useStdin:    true,
		}, nil
	}
	cmdArgs = append(cmdArgs, prompt)
	return resolvedSeat{
		commandName: cmdName,
		commandArgs: cmdArgs,
	}, nil
}

func planSeats(targets []string, explicitCmd []string, promptSet bool, prompt string) []seatResult {
	results := make([]seatResult, len(targets))
	for i, id := range targets {
		resolved, err := resolveSeatCommand(id, explicitCmd, promptSet, prompt)
		if err != nil {
			results[i] = seatResult{
				ProfileID: id,
				ExitCode:  1,
				Error:     err.Error(),
			}
			continue
		}
		results[i] = seatResult{
			ProfileID: id,
			Command:   resolved.fullCommand(),
			ExitCode:  0,
		}
	}
	return results
}

func executeSeatsParallel(ctx context.Context, targets []string, concurrency int, explicitCmd []string, promptSet bool, prompt string, overrides []string) []seatResult {
	results := make([]seatResult, len(targets))
	if len(targets) == 0 {
		return results
	}

	limit := concurrency
	if limit == 0 || limit > len(targets) {
		limit = len(targets)
	}
	sem := make(chan struct{}, limit)

	var wg sync.WaitGroup
	for i, id := range targets {
		wg.Add(1)
		go func(idx int, profileID string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[idx] = executeSeat(ctx, profileID, explicitCmd, promptSet, prompt, overrides)
		}(i, id)
	}
	wg.Wait()
	return results
}

func executeSeat(ctx context.Context, profileID string, explicitCmd []string, promptSet bool, prompt string, overrides []string) seatResult {
	start := time.Now()
	resolved, err := resolveSeatCommand(profileID, explicitCmd, promptSet, prompt)
	if err != nil {
		return seatResult{
			ProfileID:  profileID,
			ExitCode:   1,
			Error:      err.Error(),
			DurationMS: time.Since(start).Milliseconds(),
		}
	}

	var stdin io.Reader
	if resolved.useStdin {
		stdin = strings.NewReader(prompt)
	}
	var stdoutBuf, stderrBuf bytes.Buffer
	runErr := core.RunCommandWithIO(ctx, profileID, resolved.commandName, resolved.commandArgs, overrides, stdin, &stdoutBuf, &stderrBuf)

	res := seatResult{
		ProfileID:  profileID,
		Command:    resolved.fullCommand(),
		Stdout:     stdoutBuf.String(),
		Stderr:     stderrBuf.String(),
		DurationMS: time.Since(start).Milliseconds(),
	}
	if runErr != nil {
		res.ExitCode = exitCodeFromErr(runErr)
		res.Error = runErr.Error()
	}
	return res
}

func exitCodeFromErr(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if code := exitErr.ExitCode(); code > 0 {
			return code
		}
	}
	return 1
}

func writeSeatOutputs(outDir string, results []seatResult) {
	if outDir == "" {
		return
	}
	dirCreated := false
	for i := range results {
		res := &results[i]
		if err := core.ValidateProfileID(res.ProfileID); err != nil {
			if res.Error == "" {
				res.Error = fmt.Sprintf("invalid profile ID %q: %v", res.ProfileID, err)
				res.ExitCode = 1
			}
			continue
		}
		if len(res.Command) == 0 && res.Stdout == "" && res.Stderr == "" {
			continue
		}
		if !dirCreated {
			if err := os.MkdirAll(outDir, 0o755); err != nil { // #nosec G301 -- output directory holds non-secret deliberation reports
				recordSeatWriteErr(res, fmt.Errorf("create output directory %q: %w", outDir, err))
				continue
			}
			dirCreated = true
		}
		writeSingleSeatFiles(outDir, res)
	}
}

func writeSingleSeatFiles(outDir string, res *seatResult) {
	mdPath := filepath.Join(outDir, res.ProfileID+".md")
	if err := atomicfile.WriteKeepMode(mdPath, []byte(res.Stdout), 0o644); err != nil {
		recordSeatWriteErr(res, fmt.Errorf("write %s: %w", mdPath, err))
	}
	if res.Stderr == "" {
		return
	}
	errPath := filepath.Join(outDir, res.ProfileID+".err")
	if err := atomicfile.WriteKeepMode(errPath, []byte(res.Stderr), 0o644); err != nil {
		recordSeatWriteErr(res, fmt.Errorf("write %s: %w", errPath, err))
	}
}

func recordSeatWriteErr(res *seatResult, err error) {
	if res.ExitCode == 0 {
		res.ExitCode = 1
	}
	if res.Error == "" {
		res.Error = err.Error()
		return
	}
	res.Error = res.Error + "; " + err.Error()
}

func renderRunReport(w io.Writer, format string, report squadRunReport) error {
	if structured(format) {
		return renderStructured(w, format, report)
	}
	if report.DryRun {
		_, _ = fmt.Fprintf(w, "# Squad Run (dry-run): %s\n", report.Squad)
	} else {
		_, _ = fmt.Fprintf(w, "# Squad Run: %s\n", report.Squad)
	}
	for _, res := range report.Results {
		renderSeatText(w, report.DryRun, res)
	}
	return nil
}

func renderSeatText(w io.Writer, dryRun bool, res seatResult) {
	_, _ = fmt.Fprintf(w, "\n## %s\n", res.ProfileID)
	failed := res.ExitCode != 0 || res.Error != ""
	if dryRun {
		if failed {
			_, _ = fmt.Fprintf(w, "_Seat failed (exit %d):_ %s\n", res.ExitCode, res.Error)
			return
		}
		_, _ = fmt.Fprintf(w, "Command: %s\n", strings.Join(res.Command, " "))
		return
	}
	if failed {
		_, _ = fmt.Fprintf(w, "_Seat failed (exit %d):_\n", res.ExitCode)
		writeTextBlock(w, res.Stdout)
		if res.Stderr != "" {
			writeTextBlock(w, res.Stderr)
			return
		}
		if res.Error != "" {
			writeTextBlock(w, res.Error)
		}
		return
	}
	writeTextBlock(w, res.Stdout)
}

func writeTextBlock(w io.Writer, s string) {
	if s == "" {
		return
	}
	if strings.HasSuffix(s, "\n") {
		_, _ = io.WriteString(w, s)
		return
	}
	_, _ = fmt.Fprintln(w, s)
}
