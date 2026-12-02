package chat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
	corechat "hop.top/aps/internal/core/chat"
	"hop.top/kit/go/console/output"
	"hop.top/kit/go/console/progress"
)

// engineFactory constructs a CoreEngine for a single profile session.
// Package tests may swap it to inject deterministic stub engines.
var engineFactory = newEngine

// parallelReport is the structured json/yaml envelope emitted by
// `aps chat --parallel --once`.
type parallelReport struct {
	Squad   string               `json:"squad,omitempty" yaml:"squad,omitempty"`
	Prompt  string               `json:"prompt"          yaml:"prompt"`
	Results []parallelSeatResult `json:"results"         yaml:"results"`
}

// parallelSeatResult captures one participant's isolated turn outcome.
type parallelSeatResult struct {
	ProfileID  string `json:"profile_id"      yaml:"profile_id"`
	SessionID  string `json:"session_id"      yaml:"session_id"`
	Content    string `json:"content"         yaml:"content"`
	Error      string `json:"error,omitempty" yaml:"error,omitempty"`
	DurationMS int64  `json:"duration_ms"     yaml:"duration_ms"`
}

func runParallelOnce(cmd *cobra.Command, profiles []*core.Profile, opts Options) error {
	ctx := cmdContext(cmd)
	reporter := progress.FromContext(ctx)

	var progressMu sync.Mutex
	emitProgress := func(ev progress.Event) {
		progressMu.Lock()
		defer progressMu.Unlock()
		reporter.Emit(ctx, ev)
	}

	results := make([]parallelSeatResult, len(profiles))
	seatErrs := make([]error, len(profiles))

	var wg sync.WaitGroup
	wg.Add(len(profiles))
	for i, profile := range profiles {
		go func(idx int, p *core.Profile) {
			defer wg.Done()
			results[idx], seatErrs[idx] = runParallelSeat(ctx, p, opts, emitProgress)
		}(i, profile)
	}
	wg.Wait()

	report := parallelReport{
		Squad:   strings.TrimSpace(opts.Squad),
		Prompt:  opts.Once,
		Results: results,
	}
	if err := renderParallelReport(cmd.OutOrStdout(), formatOf(cmd), report); err != nil {
		return err
	}

	var failed []error
	for _, err := range seatErrs {
		if err != nil {
			failed = append(failed, err)
		}
	}
	if len(failed) > 0 {
		return errors.Join(failed...)
	}
	return nil
}

func runParallelSeat(
	ctx context.Context,
	profile *core.Profile,
	opts Options,
	emit func(progress.Event),
) (parallelSeatResult, error) {
	start := time.Now()
	res := parallelSeatResult{
		ProfileID: profile.ID,
	}
	fail := func(err error) (parallelSeatResult, error) {
		okFalse := false
		emit(progress.Event{Phase: progressPhaseTurn, Item: profile.ID, OK: &okFalse})
		res.Error = err.Error()
		res.DurationMS = time.Since(start).Milliseconds()
		return res, fmt.Errorf("seat %s: %w", profile.ID, err)
	}

	emit(progress.Event{Phase: progressPhaseTurn, Item: profile.ID})

	systemPrompt := corechat.RenderSystemPrompt(profile)
	engine, err := engineFactory(ctx, profile, opts, systemPrompt)
	if err != nil {
		return fail(err)
	}

	sess, err := startOrAttachSession(profile, "")
	if err != nil {
		return fail(err)
	}
	res.SessionID = sess.id

	priorHistory := slices.Clone(sess.messages)
	if err := sess.append(roleUser, opts.Once); err != nil {
		return fail(err)
	}

	resp, err := engine.Turn(ctx, TurnRequest{
		SessionID: sess.id,
		ProfileID: sess.profileID,
		Prompt:    opts.Once,
		Model:     opts.Model,
		NoStream:  opts.NoStream,
		History:   priorHistory,
	})
	if err != nil {
		return fail(err)
	}

	replyRole := resp.Message.Role
	if replyRole == "" {
		replyRole = roleAssistant
	}
	res.Content = resp.Message.Content
	if err := sess.append(replyRole, resp.Message.Content); err != nil {
		return fail(err)
	}

	okTrue := true
	emit(progress.Event{Phase: progressPhaseTurn, Item: profile.ID, OK: &okTrue})
	res.DurationMS = time.Since(start).Milliseconds()
	return res, nil
}

// formatOf resolves the output format from the command's --format flag,
// its root persistent --format flag, or the viper-backed global default.
func formatOf(cmd *cobra.Command) string {
	if cmd != nil {
		if f, err := cmd.Flags().GetString("format"); err == nil && f != "" {
			return strings.ToLower(f)
		}
		if root := cmd.Root(); root != nil {
			if f, err := root.PersistentFlags().GetString("format"); err == nil && f != "" {
				return strings.ToLower(f)
			}
		}
	}
	return strings.ToLower(globals.Format())
}

func renderParallelReport(w io.Writer, format string, report parallelReport) error {
	switch strings.ToLower(format) {
	case output.JSON, output.YAML:
		if err := output.Render(w, strings.ToLower(format), report); err != nil {
			return fmt.Errorf("render parallel chat report: %w", err)
		}
		return nil
	default:
		return renderParallelText(w, report.Results)
	}
}

func renderParallelText(w io.Writer, results []parallelSeatResult) error {
	var b strings.Builder
	for i, res := range results {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "## %s\n\n", res.ProfileID)
		if res.Error != "" {
			fmt.Fprintf(&b, "error: %s\n", res.Error)
			continue
		}
		b.WriteString(strings.TrimRight(res.Content, "\n"))
		b.WriteByte('\n')
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("write parallel output: %w", err)
	}
	return nil
}
