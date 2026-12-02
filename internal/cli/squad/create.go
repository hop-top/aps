package squad

import (
	"fmt"
	"io"
	"strings"

	"hop.top/aps/internal/cli/clinote"
	coresquad "hop.top/aps/internal/core/squad"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
)

func newCreateCmd() *cobra.Command {
	var squadType string
	var domain string
	var description string
	var members []string
	var goldenPath bool

	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a new squad",
		Long: `Create a new squad entry in the local squad store. The ID is
derived from the <name> argument by lower-casing and replacing
spaces with dashes. The squad is stored under
$APS_DATA_PATH/squads/<id>/manifest.yaml, so an ID that is not a
safe directory name (path separators, "..", reserved device names,
or any of : * ? " < > |) is refused.

--type and --domain are required: --type must be one of the four
team-topology values (stream-aligned, enabling,
complicated-subsystem, platform), and --domain names the squad's
domain boundary. --description and --members are optional; the
members slice takes a comma-separated list of profile IDs.

--golden-path-defined records that the squad has a defined
self-service golden path (stored as golden_path_defined in the
manifest). aps squad check requires it on every platform squad, so
pass it when creating one; it defaults to false. A squad's flags
are fixed at creation: there is no verb to edit them afterwards.

Mints a new local record. Not idempotent — re-running with the
same name on an existing squad fails. --dry-run is opted out
because the resulting record is fully determined by the flags.
Use --note to attach an audit reason that flows to the event bus
alongside the mutation. With --format json|yaml the created squad
is printed as a record, in the same shape as aps squad show.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCreate(cmd.OutOrStdout(), formatOf(cmd), args[0], squadType, domain, description, members, goldenPath)
		},
	}

	cmd.Flags().StringVar(&squadType, "type", "", "Squad type (stream-aligned, enabling, complicated-subsystem, platform)")
	cmd.Flags().StringVar(&domain, "domain", "", "Domain boundary")
	cmd.Flags().StringVar(&description, "description", "", "Squad description")
	cmd.Flags().StringSliceVar(&members, "members", nil, "Comma-separated profile IDs")
	cmd.Flags().BoolVar(&goldenPath, "golden-path-defined", false, "Mark the squad's self-service golden path as defined (required by 'aps squad check' for platform squads)")
	_ = cmd.MarkFlagRequired("type")
	_ = cmd.MarkFlagRequired("domain")
	clinote.AddFlag(cmd) // T-1291

	// T-0648 — kit 0.4 signature annotations.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyNo)
	// T-0656 — create writes a single squad entry; the result is fully
	// determined by the --type/--domain/--description/--members flags.
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "create writes a single squad entry to the local squad store; the resulting record is fully determined by the type, domain, and members flags."); err != nil {
		panic(err)
	}

	return cmd
}

func runCreate(w io.Writer, format, name, squadType, domain, description string, members []string, goldenPath bool) error {
	id := strings.ToLower(strings.ReplaceAll(name, " ", "-"))

	st := coresquad.SquadType(squadType)
	if err := st.Validate(); err != nil {
		return err
	}

	s := coresquad.Squad{
		ID:          id,
		Name:        name,
		Type:        st,
		Domain:      domain,
		Description: description,
		Members:     members,

		GoldenPathDefined: goldenPath,
	}

	if err := defaultManager.Create(s); err != nil {
		return err
	}
	for _, member := range members {
		syncProfileSquad(member, id, true)
	}

	if structured(format) {
		created, err := defaultManager.Get(id)
		if err != nil {
			return fmt.Errorf("read back squad: %w", err)
		}
		return renderStructured(w, format, newSquadRecord(created))
	}

	_, _ = fmt.Fprintf(w, "Created squad %q (%s)\n", name, id)
	_, _ = fmt.Fprintf(w, "  Type:    %s\n", squadType)
	_, _ = fmt.Fprintf(w, "  Domain:  %s\n", domain)
	if goldenPath {
		_, _ = fmt.Fprintf(w, "  Golden path: defined\n")
	}
	if len(members) > 0 {
		_, _ = fmt.Fprintf(w, "  Members: %s\n", strings.Join(members, ", "))
	}

	return nil
}
