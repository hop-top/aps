package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"hop.top/aps/internal/core"
	corechat "hop.top/aps/internal/core/chat"
	coresquad "hop.top/aps/internal/core/squad"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"
	"hop.top/kit/go/console/progress"
)

func NewCommand() *cobra.Command {
	var opts Options
	var temperature float64
	var maxTokens int
	cmd := &cobra.Command{
		Use:   "chat [profile-id]",
		Short: "Chat with a profile-backed assistant",
		Long: `Open an interactive chat session against the assistant
configured by the given aps profile or squad. The single-profile mode
is the default: aps chat <profile-id> loads the profile, instantiates
its configured engine, and drops the caller into a streaming TUI
that appends each turn to a SessionTypeChat session in the local
registry. The session ID, transcript, and metadata persist across
exits, so the same conversation can be resumed later.

Multi-profile mode activates when --squad or --invite is passed:
--squad <id> loads the member profile IDs from a local squad (and
allows omitting the positional <profile-id>), while --invite accepts a
comma-separated list or repeats. When positional <profile-id>, --squad,
and --invite are combined, participants are ordered positional first,
then squad members, then invites, deduplicated in order. In interactive
or sequential mode a round-robin turn policy selects the active speaker.

--once <prompt> bypasses the TUI entirely — the prompt is appended as
one user turn, the assistant response is printed to stdout, and the
command exits, making chat scriptable from non-interactive callers.
--parallel requires --once and runs each participant's turn
concurrently in its own isolated session with no shared cross-seat
transcript, rendering all seats in deterministic member order (and
honoring the global --format flag for json, yaml, or text output).
--parallel cannot be combined with --attach.

--attach <id> resumes an existing chat session instead of minting a
fresh one; --no-stream disables token streaming; --model overrides the
profile's configured chat model; --max-auto-turns caps autonomous
turns before returning control to the human.

Each invocation appends a turn to the underlying SessionTypeChat
session — write-local and non-idempotent. --dry-run is opted out
because the operation is an interactive REPL whose effects (LLM
turns, transcript appends) are user-driven and unbounded;
previewing would have to fake the human input that drives them.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			applySamplingOverrides(cmd.Flags(), &opts, &temperature, &maxTokens)
			primary := ""
			if len(args) > 0 {
				primary = args[0]
			}
			return Run(cmd, primary, opts)
		},
	}
	cmd.Flags().StringVar(&opts.Once, "once", "", "Send one prompt, print the assistant response, and exit")
	cmd.Flags().StringVar(&opts.Model, "model", "", "Override the configured chat model")
	cmd.Flags().BoolVar(&opts.NoStream, "no-stream", false, "Disable streaming responses")
	cmd.Flags().StringVar(&opts.Attach, "attach", "", "Attach to an existing chat session")
	cmd.Flags().StringSliceVar(&opts.Invite, "invite", nil, "Invite additional profile IDs (comma-separated or repeatable)")
	cmd.Flags().StringVar(&opts.Squad, "squad", "", "Load member profile IDs from a squad")
	cmd.Flags().BoolVar(&opts.Parallel, "parallel", false, "Run --once concurrently across each participant in isolated sessions")
	cmd.Flags().IntVar(&opts.MaxAutoTurns, "max-auto-turns", corechat.DefaultMaxAutoTurns, "Maximum autonomous turns before returning control to the human")
	cmd.Flags().Float64Var(&temperature, "temperature", 0, "Override the sampling temperature (0-2)")
	cmd.Flags().IntVar(&maxTokens, "max-tokens", 0, "Override the maximum response tokens")
	cmd.Flags().StringVar(&opts.Effort, "effort", "", "Override the reasoning effort (minimal|low|medium|high|xhigh)")
	cmd.Flags().StringVar(&opts.Verbosity, "verbosity", "", "Override the response verbosity (low|medium|high)")

	// T-0648 — kit 0.4 signature annotations. `aps chat` is the
	// interactive assistant REPL; each call appends a turn to the
	// underlying chat session, so the effect is observably non-
	// idempotent (every invocation moves state). Classify the side
	// effect as write-local because the cobra entry point initiates
	// local session state (registry append, transcript write) — the
	// LLM-call boundary lives inside the engine layer.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyNo)
	// T-0679 — depth-1 runnable leaf under `aps`; mark intentional so the
	// shape validator (kit/top-level-verb) accepts it under EnforceValidate.
	kitcli.SetTopLevelVerb(cmd)
	// T-0656 — chat is an interactive REPL that streams LLM turns;
	// there is no batch boundary on which a preview could be scoped.
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "chat opens an interactive REPL whose effects (LLM turns, transcript appends) are user-driven and unbounded; previewing would have to fake the human input that drives them."); err != nil {
		panic(err)
	}
	return cmd
}

// applySamplingOverrides copies numeric sampling flags into opts only
// when the user actually set them, so an unset flag stays "no override"
// while an explicit --temperature 0 or --max-tokens 0 still overrides.
func applySamplingOverrides(flags *pflag.FlagSet, opts *Options, temperature *float64, maxTokens *int) {
	if flags.Changed("temperature") {
		opts.Temperature = temperature
	}
	if flags.Changed("max-tokens") {
		opts.MaxTokens = maxTokens
	}
}

func Run(cmd *cobra.Command, profileID string, opts Options) error {
	if err := validateOptions(profileID, opts); err != nil {
		return err
	}
	participantIDs, err := resolveChatParticipants(profileID, opts)
	if err != nil {
		return err
	}
	profiles, err := loadProfiles(participantIDs)
	if err != nil {
		return err
	}
	if opts.Parallel {
		return runParallelOnce(cmd, profiles, opts)
	}
	activeProfile := profiles[0]
	systemPrompt, err := systemPromptForProfiles(profiles, activeProfile.ID)
	if err != nil {
		return err
	}
	ctx := cmdContext(cmd)
	engine, err := engineFactory(ctx, activeProfile, opts, systemPrompt)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return err
	}
	sess, err := startOrAttachSession(activeProfile, opts.Attach)
	if err != nil {
		return err
	}
	if opts.Once != "" {
		return runOnce(cmd, engine, sess, opts)
	}
	return runTUI(ctx, engine, sess, activeProfile, opts)
}

func validateOptions(profileID string, opts Options) error {
	if opts.Parallel && strings.TrimSpace(opts.Once) == "" {
		return &output.Error{
			Code:         output.CodeUsage,
			Message:      "--parallel requires --once <prompt>",
			SuggestedFix: "pass --once <prompt> alongside --parallel",
			ExitCode:     2,
		}
	}
	if opts.Parallel && strings.TrimSpace(opts.Attach) != "" {
		return &output.Error{
			Code:         output.CodeUsage,
			Message:      "--parallel cannot be combined with --attach",
			SuggestedFix: "remove --attach when running parallel chat sessions",
			ExitCode:     2,
		}
	}
	if strings.TrimSpace(profileID) == "" && strings.TrimSpace(opts.Squad) == "" {
		return &output.Error{
			Code:         output.CodeUsage,
			Message:      "a profile ID or --squad <id> is required",
			SuggestedFix: "pass a positional <profile-id> or --squad <id>",
			ExitCode:     2,
		}
	}
	return nil
}

func resolveChatParticipants(profileID string, opts Options) ([]string, error) {
	var squadMembers []string
	squadID := strings.TrimSpace(opts.Squad)
	if squadID != "" {
		resolved, err := coresquad.NewDefaultManager().Resolve(squadID)
		if err != nil {
			return nil, fmt.Errorf("load squad %s: %w", squadID, err)
		}
		squadMembers = resolved.EffectiveMembers
	}
	participantIDs, err := ResolveParticipants(profileID, squadMembers, opts.Invite)
	if err != nil {
		var usageErr *output.Error
		if squadID != "" && errors.As(err, &usageErr) && usageErr.Code == output.CodeUsage {
			return nil, &output.Error{
				Code:         output.CodeUsage,
				Message:      fmt.Sprintf("squad %q has no members and no other profiles were provided", squadID),
				SuggestedFix: "add members to the squad or pass a positional <profile-id> or --invite",
				ExitCode:     2,
			}
		}
		return nil, err
	}
	return participantIDs, nil
}

func cmdContext(cmd *cobra.Command) context.Context {
	if cmd != nil && cmd.Context() != nil {
		return cmd.Context()
	}
	return context.Background()
}

func runOnce(cmd *cobra.Command, engine CoreEngine, sess *chatSession, opts Options) error {
	prompt := opts.Once
	if err := sess.append(roleUser, prompt); err != nil {
		return err
	}
	ctx := cmdContext(cmd)
	r := progress.FromContext(ctx)
	r.Emit(ctx, progress.Event{Phase: progressPhaseTurn, Item: sess.profileID})
	resp, err := engine.Turn(ctx, TurnRequest{
		SessionID: sess.id,
		ProfileID: sess.profileID,
		Prompt:    prompt,
		Model:     opts.Model,
		NoStream:  opts.NoStream,
		History:   sess.messages,
	})
	if err != nil {
		okFalse := false
		r.Emit(ctx, progress.Event{Phase: progressPhaseTurn, Item: sess.profileID, OK: &okFalse})
		return err
	}
	okTrue := true
	r.Emit(ctx, progress.Event{Phase: progressPhaseTurn, Item: sess.profileID, OK: &okTrue})
	if err := sess.append(resp.Message.Role, resp.Message.Content); err != nil {
		return err
	}
	fmt.Fprintln(cmd.OutOrStdout(), resp.Message.Content)
	return nil
}

func loadProfiles(ids []string) ([]*core.Profile, error) {
	profiles := make([]*core.Profile, 0, len(ids))
	for _, id := range ids {
		profile, err := core.LoadProfile(id)
		if err != nil {
			return nil, fmt.Errorf("load profile %s: %w", id, err)
		}
		profiles = append(profiles, profile)
	}
	return profiles, nil
}

func systemPromptForProfiles(profiles []*core.Profile, activeID string) (string, error) {
	if len(profiles) <= 1 {
		return "", nil
	}
	participants, err := corechat.NewParticipants(profiles)
	if err != nil {
		return "", err
	}
	active, err := corechat.NewRoundRobinPolicy().Next(corechat.TurnState{
		Participants:  participants,
		LastSpeakerID: "",
	})
	if err != nil {
		return "", err
	}
	if activeID != "" {
		active.ID = activeID
	}
	return corechat.ComposeSystemPrompt(participants, active.ID)
}
