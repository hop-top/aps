package squad

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"hop.top/aps/internal/cli/clinote"
	coresquad "hop.top/aps/internal/core/squad"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"
)

const (
	flagEditName        = "name"
	flagEditType        = "type"
	flagEditDomain      = "domain"
	flagEditDescription = "description"
	flagEditGoldenPath  = "golden-path"
)

func newEditCmd() *cobra.Command {
	var name string
	var squadType string
	var domain string
	var description string
	var goldenPath bool
	var scope scopeFlags
	var exitCond exitFlags

	cmd := &cobra.Command{
		Use:   "edit <id>",
		Short: "Edit an existing squad",
		Long: `Update metadata, scope rules, or exit conditions on an existing
squad in $APS_DATA_PATH/squads/<id>/manifest.yaml. Only fields whose
flags are explicitly provided are modified; omitted fields, members,
contracts, and created_at are preserved.

At least one editable field flag must be provided; calling edit with
no field flags fails with exit code 2. Scope flags (--scope-op,
--scope-tool, --scope-network, --scope-file, --scope-secret) replace
their corresponding list when provided. Exit-condition flags
(--exit-criteria, --exit-target, --exit-deadline in RFC3339 or
YYYY-MM-DD) require all three together when any is given.

Local write to the squad store. Idempotent: re-running with the same
flags produces the same squad record. --dry-run is opted out because
the resulting record is fully determined by the provided flags. Use
--note to attach an audit reason that flows to the event bus
alongside the mutation. With --format json|yaml the updated squad is
printed as a record, in the same shape as aps squad show.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEdit(cmd, cmd.OutOrStdout(), formatOf(cmd), args[0], editInputs{
				name:        name,
				squadType:   squadType,
				domain:      domain,
				description: description,
				goldenPath:  goldenPath,
				scope:       scope,
				exitCond:    exitCond,
			})
		},
	}

	cmd.Flags().StringVar(&name, flagEditName, "", "Squad display name")
	cmd.Flags().StringVar(&squadType, flagEditType, "", "Squad type (stream-aligned, enabling, complicated-subsystem, platform)")
	cmd.Flags().StringVar(&domain, flagEditDomain, "", "Domain boundary")
	cmd.Flags().StringVar(&description, flagEditDescription, "", "Squad description")
	cmd.Flags().BoolVar(&goldenPath, flagEditGoldenPath, false, "Mark the squad's self-service golden path as defined")
	scope.bind(cmd)
	exitCond.bind(cmd)
	clinote.AddFlag(cmd)

	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "edit updates a single squad entry in the local squad store; the resulting record is fully determined by the provided flags."); err != nil {
		panic(err)
	}

	return cmd
}

type editInputs struct {
	name        string
	squadType   string
	domain      string
	description string
	goldenPath  bool
	scope       scopeFlags
	exitCond    exitFlags
}

func runEdit(cmd *cobra.Command, w io.Writer, format, id string, in editInputs) error {
	flags := cmd.Flags()
	changed := flags.Changed(flagEditName) ||
		flags.Changed(flagEditType) ||
		flags.Changed(flagEditDomain) ||
		flags.Changed(flagEditDescription) ||
		flags.Changed(flagEditGoldenPath) ||
		in.scope.anyChanged(cmd) ||
		in.exitCond.anyChanged(cmd)
	if !changed {
		return &output.Error{
			Code:         output.CodeUsage,
			Message:      "no changes specified: pass at least one flag to edit",
			SuggestedFix: "pass at least one flag such as --name, --type, --domain, --description, --golden-path, --scope-*, or --exit-*",
			ExitCode:     2,
		}
	}

	if flags.Changed(flagEditName) && in.name == "" {
		return &output.Error{
			Code:         output.CodeUsage,
			Message:      "squad name cannot be empty",
			SuggestedFix: "provide a non-empty value for --name",
			ExitCode:     2,
		}
	}
	if flags.Changed(flagEditType) {
		if err := coresquad.SquadType(in.squadType).Validate(); err != nil {
			return &output.Error{
				Code:         output.CodeUsage,
				Message:      err.Error(),
				SuggestedFix: "use one of: stream-aligned, enabling, complicated-subsystem, platform",
				ExitCode:     2,
			}
		}
	}

	ec, err := in.exitCond.build(cmd, id)
	if err != nil {
		return err
	}

	s, err := defaultManager.Get(id)
	if err != nil {
		return fmt.Errorf("get squad: %w", err)
	}

	if flags.Changed(flagEditName) {
		s.Name = in.name
	}
	if flags.Changed(flagEditType) {
		s.Type = coresquad.SquadType(in.squadType)
	}
	if flags.Changed(flagEditDomain) {
		s.Domain = in.domain
	}
	if flags.Changed(flagEditDescription) {
		s.Description = in.description
	}
	if flags.Changed(flagEditGoldenPath) {
		s.GoldenPathDefined = in.goldenPath
	}
	if in.scope.anyChanged(cmd) {
		s.Scope = in.scope.apply(cmd, s.Scope)
	}
	if ec != nil {
		s.ExitCondition = ec
	}

	if err := defaultManager.Update(*s); err != nil {
		return fmt.Errorf("update squad: %w", err)
	}

	updated, err := defaultManager.Get(id)
	if err != nil {
		return fmt.Errorf("read back squad: %w", err)
	}
	if structured(format) {
		return renderStructured(w, format, newSquadRecord(updated))
	}

	_, _ = fmt.Fprintf(w, "Updated squad %q (%s)\n", updated.Name, updated.ID)
	return nil
}
