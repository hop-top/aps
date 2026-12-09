package a2a

import (
	"context"
	"fmt"
	"io"

	a2a "github.com/a2aproject/a2a-go/a2a"
	"github.com/spf13/cobra"

	a2apkg "hop.top/aps/internal/a2a"
	"hop.top/aps/internal/cli/globals"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/progress"
)

// writeCancelResult reports a completed cancellation.
func writeCancelResult(w io.Writer, format, taskID, target string) error {
	if format != "" {
		return renderDoc(w, format, cancelDoc{TaskID: taskID, Target: target, Cancelled: true}, false)
	}
	_, _ = fmt.Fprintf(w, "Task %s cancelled successfully\n", taskID)
	return nil
}

func NewCancelTaskCmd() *cobra.Command {
	var targetProfile string

	cmd := &cobra.Command{
		Use:   "cancel <task-id>",
		Short: "Cancel a running A2A task",
		Long:  `Cancel a running A2A task on a target profile.`,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// T-0411 — A2A cancel is a network call to the target peer.
			if globals.IsOffline() {
				return fmt.Errorf("a2a tasks cancel: %w", globals.ErrOffline)
			}

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			taskID := a2a.TaskID(args[0])

			// T-0463 — structured progress per §6.5.
			r := progress.FromContext(ctx)
			r.Emit(ctx, progress.Event{Phase: "connect", Item: targetProfile})

			targetProf, err := loadProfile(targetProfile)
			if err != nil {
				return err
			}

			client, err := a2apkg.NewClient(targetProfile, targetProf)
			if err != nil {
				return fmt.Errorf("failed to create A2A client: %w", err)
			}

			r.Emit(ctx, progress.Event{Phase: "cancel", Item: string(taskID)})
			if err := client.CancelTask(ctx, taskID); err != nil {
				okFalse := false
				r.Emit(ctx, progress.Event{Phase: "cancel", Item: string(taskID), OK: &okFalse})
				return fmt.Errorf("failed to cancel task: %w", err)
			}
			okTrue := true
			r.Emit(ctx, progress.Event{Phase: "cancel", Item: string(taskID), OK: &okTrue})

			return writeCancelResult(cmd.OutOrStdout(), docFormat(cmd), string(taskID), targetProfile)
		},
	}

	cmd.Flags().StringVarP(&targetProfile, "target", "t", "", "Target profile ID (required)")
	if err := cmd.MarkFlagRequired("target"); err != nil {
		panic(err)
	}

	// T-0648 — kit 0.4 signature annotations. Network call to cancel a
	// remote task; repeated cancels of an already-cancelled task are
	// no-ops, so idempotent.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteShared)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)
	// T-0656 — preview would require speaking JSON-RPC to the remote
	// peer to discover task state; the wire call is the operation.
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "cancel is a remote JSON-RPC call to the target peer; previewing would require the same network round-trip that performs the cancellation."); err != nil {
		panic(err)
	}

	return cmd
}
