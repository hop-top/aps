package squad

import (
	"fmt"
	"slices"
	"time"

	"github.com/spf13/cobra"
	coresquad "hop.top/aps/internal/core/squad"
	"hop.top/kit/go/console/output"
)

const (
	flagScopeOp      = "scope-op"
	flagScopeTool    = "scope-tool"
	flagScopeNetwork = "scope-network"
	flagScopeFile    = "scope-file"
	flagScopeSecret  = "scope-secret"

	flagExitCriteria = "exit-criteria"
	flagExitTarget   = "exit-target"
	flagExitDeadline = "exit-deadline"
)

type scopeFlags struct {
	ops      []string
	tools    []string
	networks []string
	files    []string
	secrets  []string
}

func (f *scopeFlags) bind(cmd *cobra.Command) {
	cmd.Flags().StringSliceVar(&f.ops, flagScopeOp, nil, "Allowed operations (comma-separated or repeatable)")
	cmd.Flags().StringSliceVar(&f.tools, flagScopeTool, nil, "Allowed tools (comma-separated or repeatable)")
	cmd.Flags().StringSliceVar(&f.networks, flagScopeNetwork, nil, "Allowed networks (comma-separated or repeatable)")
	cmd.Flags().StringSliceVar(&f.files, flagScopeFile, nil, "Allowed file patterns (comma-separated or repeatable)")
	cmd.Flags().StringSliceVar(&f.secrets, flagScopeSecret, nil, "Allowed secret names (comma-separated or repeatable)")
}

func (f *scopeFlags) toRule() *coresquad.ScopeRule {
	if len(f.ops) == 0 && len(f.tools) == 0 && len(f.networks) == 0 && len(f.files) == 0 && len(f.secrets) == 0 {
		return nil
	}
	return &coresquad.ScopeRule{
		Operations:   slices.Clone(f.ops),
		Tools:        slices.Clone(f.tools),
		Networks:     slices.Clone(f.networks),
		FilePatterns: slices.Clone(f.files),
		Secrets:      slices.Clone(f.secrets),
	}
}

func (f *scopeFlags) anyChanged(cmd *cobra.Command) bool {
	flags := cmd.Flags()
	return flags.Changed(flagScopeOp) ||
		flags.Changed(flagScopeTool) ||
		flags.Changed(flagScopeNetwork) ||
		flags.Changed(flagScopeFile) ||
		flags.Changed(flagScopeSecret)
}

func (f *scopeFlags) apply(cmd *cobra.Command, cur *coresquad.ScopeRule) *coresquad.ScopeRule {
	if !f.anyChanged(cmd) {
		return cur
	}
	next := &coresquad.ScopeRule{}
	if cur != nil {
		next.Operations = slices.Clone(cur.Operations)
		next.Tools = slices.Clone(cur.Tools)
		next.Networks = slices.Clone(cur.Networks)
		next.FilePatterns = slices.Clone(cur.FilePatterns)
		next.Secrets = slices.Clone(cur.Secrets)
	}
	flags := cmd.Flags()
	if flags.Changed(flagScopeOp) {
		next.Operations = slices.Clone(f.ops)
	}
	if flags.Changed(flagScopeTool) {
		next.Tools = slices.Clone(f.tools)
	}
	if flags.Changed(flagScopeNetwork) {
		next.Networks = slices.Clone(f.networks)
	}
	if flags.Changed(flagScopeFile) {
		next.FilePatterns = slices.Clone(f.files)
	}
	if flags.Changed(flagScopeSecret) {
		next.Secrets = slices.Clone(f.secrets)
	}
	if isEmptyScope(next) {
		return nil
	}
	return next
}

func isEmptyScope(r *coresquad.ScopeRule) bool {
	return r == nil ||
		(len(r.Operations) == 0 &&
			len(r.Tools) == 0 &&
			len(r.Networks) == 0 &&
			len(r.FilePatterns) == 0 &&
			len(r.Secrets) == 0)
}

type exitFlags struct {
	criteria string
	target   string
	deadline string
}

func (f *exitFlags) bind(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.criteria, flagExitCriteria, "", "Exit condition criteria (requires --exit-target and --exit-deadline)")
	cmd.Flags().StringVar(&f.target, flagExitTarget, "", "Exit condition target squad (requires --exit-criteria and --exit-deadline)")
	cmd.Flags().StringVar(&f.deadline, flagExitDeadline, "", "Exit condition deadline in RFC3339 or YYYY-MM-DD (requires --exit-criteria and --exit-target)")
}

func (f *exitFlags) anyChanged(cmd *cobra.Command) bool {
	flags := cmd.Flags()
	return flags.Changed(flagExitCriteria) ||
		flags.Changed(flagExitTarget) ||
		flags.Changed(flagExitDeadline)
}

func (f *exitFlags) build(cmd *cobra.Command, squadID string) (*coresquad.ExitCondition, error) {
	anySet := f.anyChanged(cmd) || f.criteria != "" || f.target != "" || f.deadline != ""
	if !anySet {
		return nil, nil
	}
	if f.criteria == "" || f.target == "" || f.deadline == "" {
		return nil, &output.Error{
			Code:         output.CodeUsage,
			Message:      "exit condition requires all three flags: --exit-criteria, --exit-target, and --exit-deadline",
			SuggestedFix: "pass --exit-criteria, --exit-target, and --exit-deadline together",
			ExitCode:     2,
		}
	}
	deadline, err := parseExitDeadline(f.deadline)
	if err != nil {
		return nil, &output.Error{
			Code:         output.CodeUsage,
			Message:      fmt.Sprintf("invalid --exit-deadline %q: expected RFC3339 or YYYY-MM-DD", f.deadline),
			SuggestedFix: "use RFC3339 (e.g. 2026-12-31T00:00:00Z) or YYYY-MM-DD (e.g. 2026-12-31)",
			ExitCode:     2,
		}
	}
	return &coresquad.ExitCondition{
		SquadID:     squadID,
		TargetSquad: f.target,
		Criteria:    f.criteria,
		Deadline:    deadline,
	}, nil
}

func parseExitDeadline(raw string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.DateOnly, raw); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("invalid deadline %q", raw)
}
