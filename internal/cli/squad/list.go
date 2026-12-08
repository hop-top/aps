package squad

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"hop.top/aps/internal/cli/listing"
	coresquad "hop.top/aps/internal/core/squad"
	kitcli "hop.top/kit/go/console/cli"
)

// squadSummaryRow is the table/json/yaml row shape for `aps squad
// list`. Higher-priority columns survive narrow terminals.
type squadSummaryRow struct {
	ID          string `table:"ID,priority=10"           json:"id"            yaml:"id"`
	Name        string `table:"NAME,priority=9"          json:"name"          yaml:"name"`
	Type        string `table:"TYPE,priority=8"          json:"type"          yaml:"type"`
	Domain      string `table:"DOMAIN,priority=7"        json:"domain"        yaml:"domain"`
	MemberCount int    `table:"MEMBERS,priority=6"       json:"member_count"  yaml:"member_count"`
	Members     string `table:"MEMBER LIST,priority=5"   json:"members"       yaml:"members"`
}

func newListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List all squads",
		Long: `List every squad in the local squad store. Each row reports
the squad ID, name, team-topology type (stream-aligned, enabling,
complicated-subsystem, platform), domain boundary, effective member
count, and a truncated effective member-ID list (first three IDs plus
"+N" when the squad has more).

The output respects the global --format flag (table|json|yaml): json
and yaml emit an array of rows (id, name, type, domain, member_count,
members), [] when nothing matches. Squads whose manifest cannot be
read are skipped and named on stderr.

Local filter flags: --member selects squads containing a given
effective profile ID, --role selects by team-topology type, and
--include-subs also includes inline sub-squads (<parent>/<sub-id>).
Read-only: no state mutation. Idempotent.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			memberFilter, _ := cmd.Flags().GetString("member")
			roleFilter, _ := cmd.Flags().GetString("role")
			includeSubs, _ := cmd.Flags().GetBool("include-subs")

			// A squad whose manifest cannot be read is left out of the
			// listing, as profile list does for a damaged profile, but is
			// named on stderr so it is not silently lost. Only an
			// unreadable squads directory fails the command.
			squads, err := defaultManager.ListChecked()
			var skipped *coresquad.SkippedError
			switch {
			case errors.As(err, &skipped):
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: skipped unreadable squads:\n%v\n", err)
			case err != nil:
				return fmt.Errorf("list squads: %w", err)
			}

			entries := collectListEntries(squads, includeSubs)
			pred := listing.All(
				listing.MatchSlice(func(e squadListEntry) []string { return e.members }, memberFilter),
				listing.MatchString(func(e squadListEntry) string { return string(e.squad.Type) }, roleFilter),
			)
			filtered := listing.Filter(entries, pred)

			rows := make([]squadSummaryRow, 0, len(filtered))
			for _, e := range filtered {
				rows = append(rows, entryToSummaryRow(e))
			}

			return listing.RenderList(cmd.OutOrStdout(), formatOf(cmd), rows)
		},
	}

	cmd.Flags().String("member", "", "Filter to squads containing this profile ID")
	cmd.Flags().String("role", "", "Filter by squad type (stream-aligned, enabling, complicated-subsystem, platform)")
	cmd.Flags().Bool("include-subs", false, "Include inline sub-squads (<parent>/<sub-id>) in the listing")

	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

type squadListEntry struct {
	id      string
	squad   coresquad.Squad
	members []string
}

func collectListEntries(squads []coresquad.Squad, includeSubs bool) []squadListEntry {
	entries := make([]squadListEntry, 0, len(squads))
	for _, s := range squads {
		entries = appendSquadListEntries(entries, s.ID, s, includeSubs)
	}
	return entries
}

func appendSquadListEntries(dst []squadListEntry, canonicalID string, s coresquad.Squad, includeSubs bool) []squadListEntry {
	members := s.Members
	if resolved, err := defaultManager.ResolveEffectiveMembers(canonicalID); err == nil {
		members = resolved
	}
	dst = append(dst, squadListEntry{
		id:      canonicalID,
		squad:   s,
		members: members,
	})
	if !includeSubs {
		return dst
	}
	for _, sub := range s.SubSquads {
		dst = appendSquadListEntries(dst, canonicalID+"/"+sub.ID, sub, true)
	}
	return dst
}

func entryToSummaryRow(e squadListEntry) squadSummaryRow {
	return squadSummaryRow{
		ID:          e.id,
		Name:        e.squad.Name,
		Type:        string(e.squad.Type),
		Domain:      e.squad.Domain,
		MemberCount: len(e.members),
		Members:     truncateSquadMembers(e.members, 3),
	}
}

// squadToSummaryRow projects a Squad into the row shape rendered by
// `aps squad list`. Member list is comma-joined and truncated to 3
// IDs (+N suffix when more) for table readability.
func squadToSummaryRow(s coresquad.Squad) squadSummaryRow {
	return entryToSummaryRow(squadListEntry{
		id:      s.ID,
		squad:   s,
		members: s.Members,
	})
}

// truncateSquadMembers joins up to max IDs with ", ", appending "+N"
// when the slice is longer.
func truncateSquadMembers(ids []string, max int) string {
	if len(ids) <= max {
		return strings.Join(ids, ", ")
	}
	return strings.Join(ids[:max], ", ") + ", +" + strconv.Itoa(len(ids)-max)
}
