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
	var scope scopeFlags
	var exitCond exitFlags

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
pass it when creating one; it defaults to false.

Optional --scope-op, --scope-tool, --scope-network, --scope-file,
and --scope-secret flags record resource scope rules. Optional
--exit-criteria, --exit-target, and --exit-deadline (RFC3339 or
YYYY-MM-DD) flags record an exit condition (all three must be
passed together when any is given) for enabling squads. Use
aps squad edit to update fields after creation.

Mints a new local record. Not idempotent — re-running with the
same name on an existing squad fails. --dry-run is opted out
because the resulting record is fully determined by the flags.
Use --note to attach an audit reason that flows to the event bus
alongside the mutation. With --format json|yaml the created squad
is printed as a record, in the same shape as aps squad show.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := squadIDFromName(args[0])
			ec, err := exitCond.build(cmd, id)
			if err != nil {
				return err
			}
			return runCreate(cmd.OutOrStdout(), formatOf(cmd), createInputs{
				name:          args[0],
				squadType:     squadType,
				domain:        domain,
				description:   description,
				members:       members,
				goldenPath:    goldenPath,
				scope:         scope.toRule(),
				exitCondition: ec,
			})
		},
	}

	cmd.Flags().StringVar(&squadType, "type", "", "Squad type (stream-aligned, enabling, complicated-subsystem, platform)")
	cmd.Flags().StringVar(&domain, "domain", "", "Domain boundary")
	cmd.Flags().StringVar(&description, "description", "", "Squad description")
	cmd.Flags().StringSliceVar(&members, "members", nil, "Comma-separated profile IDs")
	cmd.Flags().BoolVar(&goldenPath, "golden-path-defined", false, "Mark the squad's self-service golden path as defined (required by 'aps squad check' for platform squads)")
	scope.bind(cmd)
	exitCond.bind(cmd)
	_ = cmd.MarkFlagRequired("type")
	_ = cmd.MarkFlagRequired("domain")
	clinote.AddFlag(cmd)

	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyNo)
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "create writes a single squad entry to the local squad store; the resulting record is fully determined by the type, domain, and members flags."); err != nil {
		panic(err)
	}

	return cmd
}

func squadIDFromName(name string) string {
	return strings.ToLower(strings.ReplaceAll(name, " ", "-"))
}

type createInputs struct {
	name          string
	squadType     string
	domain        string
	description   string
	members       []string
	goldenPath    bool
	scope         *coresquad.ScopeRule
	exitCondition *coresquad.ExitCondition
}

func runCreate(w io.Writer, format string, in createInputs) error {
	id := squadIDFromName(in.name)

	st := coresquad.SquadType(in.squadType)
	if err := st.Validate(); err != nil {
		return fmt.Errorf("validate squad type: %w", err)
	}

	s := coresquad.Squad{
		ID:                id,
		Name:              in.name,
		Type:              st,
		Domain:            in.domain,
		Description:       in.description,
		Members:           in.members,
		GoldenPathDefined: in.goldenPath,
		Scope:             in.scope,
		ExitCondition:     in.exitCondition,
	}

	if err := defaultManager.Create(s); err != nil {
		return fmt.Errorf("create squad: %w", err)
	}
	for _, member := range in.members {
		syncProfileSquad(member, id, true)
	}

	if structured(format) {
		created, err := defaultManager.Get(id)
		if err != nil {
			return fmt.Errorf("read back squad: %w", err)
		}
		return renderStructured(w, format, newSquadRecord(created))
	}

	_, _ = fmt.Fprintf(w, "Created squad %q (%s)\n", in.name, id)
	_, _ = fmt.Fprintf(w, "  Type:    %s\n", in.squadType)
	_, _ = fmt.Fprintf(w, "  Domain:  %s\n", in.domain)
	if in.goldenPath {
		_, _ = fmt.Fprintf(w, "  Golden path: defined\n")
	}
	if len(in.members) > 0 {
		_, _ = fmt.Fprintf(w, "  Members: %s\n", strings.Join(in.members, ", "))
	}

	return nil
}
