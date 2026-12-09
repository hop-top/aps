package workspace

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"hop.top/aps/internal/cli/prompt"
	"hop.top/aps/internal/core/multidevice"
	"hop.top/aps/internal/styles"
	kitcli "hop.top/kit/go/console/cli"
)

func newConflictsResolveCmd() *cobra.Command {
	var (
		strategy   string
		choice     string
		force      bool
		jsonOutput bool
	)

	cmd := &cobra.Command{
		Use:   "resolve <conflict-id>",
		Short: "Resolve a conflict",
		Long: `Resolve a workspace conflict using the specified strategy.

Strategies:
  lww     Last-write-wins: the most recent event wins
  manual  Choose a specific event as the winner

Use --dry-run to see what would happen without applying changes.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			workspaceID, _ := cmd.Flags().GetString("workspace")
			if workspaceID == "" {
				return fmt.Errorf("--workspace is required")
			}
			// T-0648 — read --dry-run from the kit-managed persistent global
			// rather than a local re-declaration that would shadow it.
			dryRun, _ := cmd.Flags().GetBool("dry-run")
			return runConflictResolve(
				cmd, args[0], workspaceID, strategy, choice,
				dryRun, force,
			)
		},
	}

	cmd.Flags().StringVar(&strategy, "strategy", "lww",
		"Resolution strategy: lww, manual")
	cmd.Flags().StringVar(&choice, "choice", "",
		"Event ID to choose as winner (for manual strategy)")
	cmd.Flags().BoolVar(&force, "force", false,
		"Skip confirmation prompt")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, jsonFlagUsage)

	// T-0648 — applies a resolution to local workspace state; resolving
	// an already-resolved conflict is a no-op (idempotent).
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

func runConflictResolve(
	cmd *cobra.Command,
	conflictID, workspaceID, strategy, choice string,
	dryRun, force bool,
) error {
	// Under a structured format stdout carries only the result
	// document; the preview and prompts move to stderr.
	jsonOut := structured(formatOf(cmd))
	var pw io.Writer = os.Stdout
	if jsonOut {
		pw = cmd.ErrOrStderr()
	}
	mgr := multidevice.NewManager()
	conflict, err := mgr.GetConflict(workspaceID, conflictID)
	if err != nil {
		return fmt.Errorf("conflict '%s' not found in workspace '%s'",
			conflictID, workspaceID)
	}

	if conflict.Status == multidevice.ConflictResolved {
		if jsonOut {
			_, err := emit(cmd, map[string]string{
				"conflict_id":  conflictID,
				keyWorkspaceID: workspaceID,
				keyStatus:      "already_resolved",
			})
			return err
		}
		fmt.Printf(dimStyle.Render(
			"Conflict '%s' is already resolved.")+"\n", conflictID)
		return nil
	}

	// Validate strategy.
	switch strategy {
	case "lww", "manual":
		// ok
	default:
		return fmt.Errorf("invalid strategy '%s': must be lww or manual",
			strategy)
	}

	if strategy == "manual" && choice == "" {
		// List events for the user to choose from.
		_, _ = fmt.Fprintln(pw, boldStyle.Render("Choose a winning event:"))
		_, _ = fmt.Fprintln(pw)
		for i, evt := range conflict.Events {
			_, _ = fmt.Fprintf(pw, "  %d. %s (device: %s, time: %s)\n",
				i+1, evt.ID, evt.DeviceID,
				evt.Timestamp.Format("15:04:05"))
		}
		return fmt.Errorf("use --choice <event-id> to select a winner")
	}

	// Show what will happen.
	_, _ = fmt.Fprintf(pw, "  Conflict:  %s\n", boldStyle.Render(conflictID))
	_, _ = fmt.Fprintf(pw, "  Resource:  %s\n", conflict.Resource)
	_, _ = fmt.Fprintf(pw, "  Strategy:  %s\n", strategy)
	_, _ = fmt.Fprintf(pw, "  Events:    %d conflicting versions\n", len(conflict.Events))
	_, _ = fmt.Fprintln(pw)

	if strategy == "lww" {
		// Preview LWW winner.
		var latest *multidevice.WorkspaceEvent
		for _, evt := range conflict.Events {
			if latest == nil || evt.Timestamp.After(latest.Timestamp) {
				latest = evt
			}
		}
		if latest != nil {
			_, _ = fmt.Fprintf(pw, "  Winner:    %s (device: %s, latest write)\n",
				latest.ID, latest.DeviceID)
		}
	} else if choice != "" {
		_, _ = fmt.Fprintf(pw, "  Winner:    %s (manual choice)\n", choice)
	}

	if dryRun {
		_, _ = fmt.Fprintln(pw)
		_, _ = fmt.Fprintln(pw, dimStyle.Render("  No changes made. Remove --dry-run to apply."))
		if jsonOut {
			_, err := emit(cmd, map[string]string{
				"conflict_id":  conflictID,
				keyWorkspaceID: workspaceID,
				"strategy":     strategy,
				keyStatus:      "dry_run",
			})
			return err
		}
		return nil
	}

	if !force {
		confirmed, err := prompt.Confirm("Apply this resolution?", "--force")
		if err != nil {
			return err
		}
		if !confirmed {
			_, _ = fmt.Fprintln(pw, "  Cancelled.")
			return nil
		}
	}

	if err := mgr.ResolveConflict(
		workspaceID, conflictID, strategy, choice,
	); err != nil {
		return err
	}

	if done, err := emit(cmd, map[string]string{
		"conflict_id":  conflictID,
		keyWorkspaceID: workspaceID,
		"strategy":     strategy,
		keyStatus:      "resolved",
	}); done || err != nil {
		return err
	}

	fmt.Printf("\n%s Conflict '%s' resolved using %s strategy.\n",
		styles.Success.Render("OK"), conflictID, strategy)

	return nil
}
