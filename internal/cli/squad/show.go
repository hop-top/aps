package squad

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"
	coresquad "hop.top/aps/internal/core/squad"
	kitcli "hop.top/kit/go/console/cli"
)

func newShowCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show <id-or-path>",
		Short: "Show squad details",
		Long: `Print the full record for a single squad or inline sub-squad
(<parent>/<sub-id>) — canonical ID, name, team-topology type, domain
boundary, description, resolved effective member ID list (no
truncation, unlike aps squad list), composition metadata when present,
effective scope, and created/updated timestamps. Squads are stored in
$APS_DATA_PATH/squads/<id>/manifest.yaml; an unknown ID or sub-squad
path is a "squad not found" error, and a manifest that cannot be read
is an error naming the file.

The output respects the global --format flag: json and yaml emit
the squad record alone, as one object (id, name, type, domain,
description, members, golden_path_defined, created_at, updated_at;
members is a list of resolved effective profile IDs, [] when empty,
with direct_members, sub_squads, and squad_refs added when composed);
any other format prints the text view.

Read-only: no state mutation. Idempotent.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runShow(cmd.OutOrStdout(), args[0], formatOf(cmd))
		},
	}
	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	return cmd
}

func runShow(w io.Writer, id, format string) error {
	resolved, err := defaultManager.Resolve(id)
	if err != nil {
		return fmt.Errorf("show squad: %w", err)
	}
	s := &resolved.Squad

	if structured(format) {
		return renderStructured(w, format, newResolvedSquadRecord(defaultManager, resolved))
	}

	composed := len(s.SubSquads) > 0 || len(s.SquadRefs) > 0

	_, _ = fmt.Fprintf(w, "Squad: %s\n", s.Name)
	_, _ = fmt.Fprintf(w, "  ID:          %s\n", resolved.CanonicalID)
	_, _ = fmt.Fprintf(w, "  Type:        %s\n", s.Type)
	_, _ = fmt.Fprintf(w, "  Domain:      %s\n", s.Domain)
	if s.Description != "" {
		_, _ = fmt.Fprintf(w, "  Description: %s\n", s.Description)
	}
	_, _ = fmt.Fprintf(w, "  Members:     %s\n", formatMembers(resolved.EffectiveMembers))
	if composed {
		_, _ = fmt.Fprintf(w, "  Direct:      %s\n", formatMembers(s.Members))
		if len(s.SubSquads) > 0 {
			subIDs := make([]string, len(s.SubSquads))
			for i, sub := range s.SubSquads {
				subIDs[i] = resolved.CanonicalID + "/" + sub.ID
			}
			_, _ = fmt.Fprintf(w, "  Sub-squads:  %s\n", strings.Join(subIDs, ", "))
		}
		if len(s.SquadRefs) > 0 {
			_, _ = fmt.Fprintf(w, "  References:  %s\n", formatSquadRefs(s.SquadRefs))
		}
	}
	_, _ = fmt.Fprintf(w, "  Golden path: %s\n", yesNo(s.GoldenPathDefined))
	if scopeLine := formatScope(resolved.EffectiveScope); scopeLine != "" {
		_, _ = fmt.Fprintf(w, "  Scope:       %s\n", scopeLine)
	}
	if s.ExitCondition != nil {
		_, _ = fmt.Fprintf(w, "  Exit:        target=%s deadline=%s criteria=%q\n",
			s.ExitCondition.TargetSquad,
			s.ExitCondition.Deadline.Format(time.RFC3339),
			s.ExitCondition.Criteria,
		)
	}
	_, _ = fmt.Fprintf(w, "  Created:     %s\n", s.CreatedAt.Format("2006-01-02 15:04:05"))
	_, _ = fmt.Fprintf(w, "  Updated:     %s\n", s.UpdatedAt.Format("2006-01-02 15:04:05"))

	return nil
}

func formatScope(r *coresquad.ScopeRule) string {
	if r == nil {
		return ""
	}
	var parts []string
	if len(r.Operations) > 0 {
		parts = append(parts, "ops="+strings.Join(r.Operations, ","))
	}
	if len(r.Tools) > 0 {
		parts = append(parts, "tools="+strings.Join(r.Tools, ","))
	}
	if len(r.Networks) > 0 {
		parts = append(parts, "networks="+strings.Join(r.Networks, ","))
	}
	if len(r.FilePatterns) > 0 {
		parts = append(parts, "files="+strings.Join(r.FilePatterns, ","))
	}
	if len(r.Secrets) > 0 {
		parts = append(parts, "secrets="+strings.Join(r.Secrets, ","))
	}
	return strings.Join(parts, "; ")
}

func formatMembers(members []string) string {
	if len(members) == 0 {
		return "(none)"
	}
	return strings.Join(members, ", ")
}

func yesNo(b bool) string {
	if b {
		return "defined"
	}
	return "not defined"
}
