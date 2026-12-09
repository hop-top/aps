package workspace

import (
	"fmt"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/dryrun"
	"hop.top/aps/internal/cli/prompt"
	collab "hop.top/aps/internal/core/collaboration"
	kitcli "hop.top/kit/go/console/cli"
)

// NewCreateCmd creates the "workspace create" command.
// T-0394 — renamed from "new" per CLI conventions §3.1.
func NewCreateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a collaboration workspace",
		Long: `Create a new multi-agent collaboration workspace.

A workspace provides a shared context where agents coordinate,
exchange tasks, and resolve conflicts. --dry-run validates the input,
prints the plan and creates nothing.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			profile, err := resolveProfile(cmd)
			if err != nil {
				return err
			}

			description, _ := cmd.Flags().GetString("description")
			policy, _ := cmd.Flags().GetString("resolution-policy")

			if kitcli.IsDryRun(cmd) {
				config := collab.WorkspaceConfig{
					Name:           name,
					Description:    description,
					OwnerProfileID: profile,
					DefaultPolicy:  collab.ResolutionStrategy(policy),
				}
				if err := config.Validate(); err != nil {
					return fmt.Errorf("invalid workspace config: %w", err)
				}
				_, err := dryrun.Preview(cmd,
					map[string]any{"name": name, "owner": profile, "description": description, "resolution_policy": policy},
					dryrun.Effect("create", "workspace:"+name, true, "owned by "+profile+"; undo with: aps workspace remove"),
				)
				return dryrun.Wrap(err)
			}

			// Interactive prompts when flags not provided and stdin is a
			// terminal; headless callers get the flag defaults.
			interactive := prompt.Interactive()
			if description == "" && interactive {
				if err := huh.NewInput().
					Title("Description (optional)").
					Value(&description).
					Run(); err != nil {
					return err
				}
			}

			if !cmd.Flags().Changed("resolution-policy") && interactive {
				if err := huh.NewSelect[string]().
					Title("Conflict resolution policy").
					Options(
						huh.NewOption("priority", "priority"),
						huh.NewOption("consensus", "consensus"),
						huh.NewOption("keep-last", "keep-last"),
						huh.NewOption("keep-first", "keep-first"),
						huh.NewOption("voting", "voting"),
					).
					Value(&policy).
					Run(); err != nil {
					return err
				}
			}

			mgr, err := getManager()
			if err != nil {
				return err
			}

			config := collab.WorkspaceConfig{
				Name:           name,
				Description:    description,
				OwnerProfileID: profile,
				DefaultPolicy:  collab.ResolutionStrategy(policy),
			}

			// T-1291 — attach --note to ctx BEFORE the manager call.
			ctx := clinote.WithContext(cmd.Context(), clinote.FromCmd(cmd))
			ws, err := mgr.Create(ctx, config)
			if err != nil {
				return err
			}

			if done, err := emit(cmd, ws); done || err != nil {
				return err
			}

			fmt.Printf("Created workspace '%s'\n", name)
			fmt.Println()
			fmt.Println("  Next steps:")
			fmt.Printf("    aps workspace join %s\n", name)
			fmt.Printf("    aps workspace use %s\n", name)

			return nil
		},
	}

	addProfileFlag(cmd)
	_ = cmd.MarkFlagRequired("profile")
	cmd.Flags().String("description", "", "Workspace description")
	cmd.Flags().String("resolution-policy", "priority", "Conflict resolution policy")
	addJSONFlag(cmd)
	clinote.AddFlag(cmd) // T-1291

	// T-0648 — mints a new workspace; each invocation creates state, so
	// not natively idempotent.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyNo)

	return cmd
}
