package session

import (
	"fmt"
	"os/exec"

	"github.com/spf13/cobra"
	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/core/session"
	kitcli "hop.top/kit/go/console/cli"
)

func NewDetachCmd() *cobra.Command {
	var all bool

	cmd := &cobra.Command{
		Use:   "detach [session-id]",
		Short: "Detach from a running session",
		Long: `Disconnect attached tmux clients from a session without
terminating it. The target session is identified by [session-id]
or, with --all, every active session in the registry is detached
in one pass. The session itself keeps running on the backing tmux
server and can be re-attached later via aps session attach.
--format json or --format yaml prints one document ({detached, count,
sessions}) instead of the progress lines.

Local mutation against the tmux server only — no registry state
changes. Idempotent: an already-detached session stays detached
and the command reports the detach count.

--dry-run is opted out because preview would only restate the
session ID being detached. Pair with aps session attach to
reconnect, or aps session terminate to stop the session entirely.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			registry := session.GetRegistry()

			if all {
				return detachAll(registry)
			}

			if len(args) == 0 {
				return fmt.Errorf("session ID required or use --all flag")
			}

			sessionID := args[0]
			return detachFromSession(registry, sessionID)
		},
	}

	cmd.Flags().BoolVarP(&all, "all", "a", false, "Detach from all sessions")
	clinote.AddFlag(cmd) // T-1291

	// T-0648 — kit 0.4 signature annotations. Detaching a tmux client
	// is reversible (the session itself keeps running) and naturally
	// idempotent (an already-detached session stays detached).
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	// T-0656 — detach disconnects the tmux client from the session;
	// preview would only restate the session ID being detached.
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "detach disconnects the tmux client from the named session; the session itself keeps running and previewing would only restate the session ID."); err != nil {
		panic(err)
	}

	return cmd
}

func detachFromSession(registry *session.SessionRegistry, sessionID string) error {
	sess, err := registry.Get(sessionID)
	if err != nil {
		return fmt.Errorf("session not found: %w", err)
	}

	if sess.TmuxSocket == "" {
		return fmt.Errorf("session does not have a tmux socket")
	}

	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		return fmt.Errorf("tmux not found: %w", err)
	}

	if sess.Status != session.SessionActive {
		return fmt.Errorf("session %s is not active (status: %s)", sessionID, sess.Status)
	}

	format := structuredFormat()
	_, _ = fmt.Fprintf(noteWriter(format), "Detaching from session %s\n", sessionID)

	cmd := exec.Command(tmuxPath, "-S", sess.TmuxSocket, "detach-client", "-s", sess.ID)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to detach: %w", err)
	}

	if format != "" {
		return emitDoc(format, newDetachDoc([]string{sess.ID}))
	}
	return nil
}

func detachAll(registry *session.SessionRegistry) error {
	format := structuredFormat()
	sessions := registry.List()
	if len(sessions) == 0 {
		if format != "" {
			return emitDoc(format, newDetachDoc(nil))
		}
		fmt.Println("No active sessions")
		return nil
	}

	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		return fmt.Errorf("tmux not found: %w", err)
	}

	var detached int
	var ids []string
	for _, sess := range sessions {
		if sess.Status == session.SessionActive && sess.TmuxSocket != "" {
			cmd := exec.Command(tmuxPath, "-S", sess.TmuxSocket, "detach-client", "-s", sess.ID)
			if err := cmd.Run(); err == nil {
				detached++
				ids = append(ids, sess.ID)
				_, _ = fmt.Fprintf(noteWriter(format), "Detached from session %s\n", sess.ID)
			}
		}
	}

	if format != "" {
		return emitDoc(format, newDetachDoc(ids))
	}
	fmt.Printf("Detached from %d session(s)\n", detached)
	return nil
}
