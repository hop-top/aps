package a2a

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	a2a "github.com/a2aproject/a2a-go/a2a"
	"github.com/spf13/cobra"

	a2apkg "hop.top/aps/internal/a2a"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
	"hop.top/aps/internal/logging"
	kitcli "hop.top/kit/go/console/cli"
)

func NewGetTaskCmd() *cobra.Command {
	var historyLength int

	cmd := &cobra.Command{
		Use:   "show <task-id>",
		Short: "Show details of a specific A2A task",
		Long:  `Retrieve detailed information about a specific A2A task including its message history.`,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			taskID := a2a.TaskID(args[0])

			// T-0648 — read --profile / --format from the tool-level
			// globals registered on root.Viper (see internal/cli/root.go)
			// rather than shadowing them with local flags.
			profileID := globals.Profile()
			if profileID == "" {
				return errors.New("--profile is required")
			}
			format := docFormat(cmd)

			profile, err := loadProfile(profileID)
			if err != nil {
				return err
			}

			agentsDir, err := core.GetAgentsDir()
			if err != nil {
				return fmt.Errorf("failed to get agents directory: %w", err)
			}

			config := &a2apkg.StorageConfig{
				BasePath: filepath.Join(agentsDir, "a2a", profile.ID),
			}

			storage, err := a2apkg.NewStorage(config)
			if err != nil {
				return fmt.Errorf("failed to create storage: %w", err)
			}

			task, _, err := storage.Get(ctx, taskID)
			if err != nil {
				if errors.Is(err, a2a.ErrTaskNotFound) {
					return fmt.Errorf("task not found: %s", taskID)
				}
				return fmt.Errorf("failed to get task: %w", err)
			}

			// Limit history if requested
			if historyLength > 0 && len(task.History) > historyLength {
				task.History = task.History[len(task.History)-historyLength:]
			}

			w := cmd.OutOrStdout()
			if format != "" {
				// Task.History.Parts can include peer-supplied text
				// that carries secrets (O5 surface in
				// docs/cli/redact-inventory.md). The text path
				// already redacts via logging.Apply in
				// printTaskDetails; the structured path redacts the
				// serialized bytes so --format json|yaml doesn't
				// bypass it.
				return renderDoc(w, format, task, true)
			}
			return printTaskDetails(w, task)
		},
	}

	cmd.Flags().IntVar(&historyLength, "history", 0, "Limit message history length")

	// T-0648 — kit 0.4 signature annotations.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

func printTaskDetails(w io.Writer, task *a2a.Task) error {
	_, _ = fmt.Fprintf(w, "Task ID: %s\n", task.ID)
	_, _ = fmt.Fprintf(w, "Status: %s\n", task.Status.State)
	_, _ = fmt.Fprintf(w, "\nMessage History (%d messages):\n", len(task.History))
	_, _ = fmt.Fprintln(w, "---")

	for i, msg := range task.History {
		_, _ = fmt.Fprintf(w, "\nMessage %d (ID: %s, Role: %s):\n", i+1, msg.ID, msg.Role)
		for j, part := range msg.Parts {
			switch p := part.(type) {
			case a2a.TextPart:
				// T-0460 — text parts are peer-supplied (O5 in
				// docs/cli/redact-inventory.md). Redact value.
				_, _ = fmt.Fprintf(w, "  Part %d [text]: %s\n", j+1, logging.Apply(p.Text))
			case a2a.FilePart:
				_, _ = fmt.Fprintf(w, "  Part %d [file]\n", j+1)
			case a2a.DataPart:
				_, _ = fmt.Fprintf(w, "  Part %d [data]\n", j+1)
			default:
				_, _ = fmt.Fprintf(w, "  Part %d [unknown]\n", j+1)
			}
		}
	}

	if len(task.Artifacts) > 0 {
		_, _ = fmt.Fprintf(w, "\nArtifacts (%d):\n", len(task.Artifacts))
		for id, artifact := range task.Artifacts {
			_, _ = fmt.Fprintf(w, "  - %d: %d parts\n", id, len(artifact.Parts))
		}
	}

	return nil
}
