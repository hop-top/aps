package skill

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"

	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/skills"
)

type skillStatsRecord struct {
	TotalInvocations int64                           `json:"total_invocations" yaml:"total_invocations"`
	TotalCompletions int64                           `json:"total_completions" yaml:"total_completions"`
	TotalFailures    int64                           `json:"total_failures" yaml:"total_failures"`
	BySkill          map[string]skillBreakdownRecord `json:"by_skill" yaml:"by_skill"`
}

type skillBreakdownRecord struct {
	Invocations       int64   `json:"invocations" yaml:"invocations"`
	Completions       int64   `json:"completions" yaml:"completions"`
	Failures          int64   `json:"failures" yaml:"failures"`
	TotalDurationMs   int64   `json:"total_duration_ms" yaml:"total_duration_ms"`
	SuccessRate       float64 `json:"success_rate" yaml:"success_rate"`
	AverageDurationMs float64 `json:"average_duration_ms" yaml:"average_duration_ms"`
}

// newStatsCmd creates the 'skill stats' command.
func newStatsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "stats",
		Short: "Show skill usage statistics",
		Long: `Show recorded skill invocation telemetry for the active
profile: total invocations, completions, and failures across all
skills, then a per-skill breakdown (invocations, completions,
failures, success rate, average duration in ms). The telemetry
store is populated by aps skill run as it tracks invocation,
completion, and failure events.

The --profile global selects which profile's telemetry to read.
The output respects the global --format flag: json and yaml emit
a single structured document (with total_invocations 0 and an empty
by_skill map when no usage is recorded); any other format prints
the human summary ("No skill usage recorded yet." when empty).
Read-only: idempotent.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			profileID := globals.Profile()
			cfg := skills.DefaultConfig()
			telemetry, err := skills.NewTelemetry(&cfg.Telemetry)
			if err != nil {
				return fmt.Errorf("failed to initialize telemetry: %w", err)
			}

			stats, err := telemetry.GetStats(profileID, time.Time{})
			if err != nil {
				return fmt.Errorf("failed to get stats: %w", err)
			}

			return writeSkillStats(cmd.OutOrStdout(), formatOf(cmd), stats)
		},
	}

	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

func formatOf(cmd *cobra.Command) string {
	f, _ := cmd.Flags().GetString("format")
	if f == "" {
		f = globals.Format()
	}
	return strings.ToLower(f)
}

func writeSkillStats(w io.Writer, format string, stats *skills.UsageStats) error {
	if stats == nil {
		stats = &skills.UsageStats{}
	}

	switch strings.ToLower(format) {
	case output.JSON, output.YAML:
		rec := buildSkillStatsRecord(stats)
		return output.Render(w, strings.ToLower(format), rec)
	}

	if stats.TotalInvocations == 0 {
		_, _ = fmt.Fprintln(w, "No skill usage recorded yet.")
		return nil
	}

	_, _ = fmt.Fprintf(w, "Total Invocations: %d\n", stats.TotalInvocations)
	_, _ = fmt.Fprintf(w, "Total Completions: %d\n", stats.TotalCompletions)
	_, _ = fmt.Fprintf(w, "Total Failures:    %d\n", stats.TotalFailures)
	_, _ = fmt.Fprintln(w)

	_, _ = fmt.Fprintln(w, "By Skill:")
	names := make([]string, 0, len(stats.BySkill))
	for skillName := range stats.BySkill {
		names = append(names, skillName)
	}
	slices.Sort(names)

	for _, skillName := range names {
		skillStats := stats.BySkill[skillName]
		if skillStats == nil {
			continue
		}
		_, _ = fmt.Fprintf(w, "  %s:\n", skillName)
		_, _ = fmt.Fprintf(w, "    Invocations: %d\n", skillStats.Invocations)
		_, _ = fmt.Fprintf(w, "    Completions: %d\n", skillStats.Completions)
		_, _ = fmt.Fprintf(w, "    Failures:    %d\n", skillStats.Failures)
		_, _ = fmt.Fprintf(w, "    Success Rate: %.1f%%\n", skillStats.SuccessRate()*100)
		if skillStats.Completions > 0 {
			_, _ = fmt.Fprintf(w, "    Avg Duration: %.1fms\n", skillStats.AverageDurationMs())
		}
		_, _ = fmt.Fprintln(w)
	}

	return nil
}

func buildSkillStatsRecord(stats *skills.UsageStats) skillStatsRecord {
	bySkill := make(map[string]skillBreakdownRecord, len(stats.BySkill))
	for name, s := range stats.BySkill {
		if s == nil {
			continue
		}
		bySkill[name] = skillBreakdownRecord{
			Invocations:       s.Invocations,
			Completions:       s.Completions,
			Failures:          s.Failures,
			TotalDurationMs:   s.TotalDurationMs,
			SuccessRate:       s.SuccessRate(),
			AverageDurationMs: s.AverageDurationMs(),
		}
	}
	return skillStatsRecord{
		TotalInvocations: stats.TotalInvocations,
		TotalCompletions: stats.TotalCompletions,
		TotalFailures:    stats.TotalFailures,
		BySkill:          bySkill,
	}
}
