package session

import (
	"context"
	"fmt"
	"os"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/policygate"
	"hop.top/aps/internal/cli/prompt"
	"hop.top/aps/internal/core/session"

	"github.com/spf13/cobra"
	"hop.top/aps/internal/cli/confirmtoken"
	kitcli "hop.top/kit/go/console/cli"
)

func NewDeleteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete <session-id>",
		Short: "Delete a session",
		Long: `Remove a session entry from the registry and tear down the
backing tmux server. Tmux teardown failures (server already gone,
benign races) are logged as warnings but do not abort the
registry unregister — the session is going away regardless. The
user is prompted for confirmation unless --force is passed.
--format json or --format yaml prints one document ({id, deleted})
instead of the confirmation line.

Before the registry write, the command publishes a synchronous
policy pre-persisted event on the kit policy bus with Op=delete
and kind=session; any sync subscriber (the runtime policy engine
wired in PersistentPreRunE) can veto by returning a policy denial.
When the session is bound to a workspace, the workspace ID is
stuffed into request_attrs so the principal resolver can surface
the calling profile's workspace role as principal.role.

Destructive: the session record is removed irreversibly. The
destructive-token confirmation flow gates the apply path, and
--dry-run is opted out because preview would only restate the
session ID. Idempotent on already-absent records. Use --note to
attach an audit reason that flows to the SessionStopped event.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID := args[0]

			registry := session.GetRegistry()

			sess, err := registry.Get(sessionID)
			if err != nil {
				return fmt.Errorf("failed to get session: %w", err)
			}

			force, _ := cmd.Flags().GetBool("force")

			if !force {
				confirmed, err := prompt.Confirm(
					fmt.Sprintf("Delete session %s?", sessionID), "--force")
				if err != nil {
					return err
				}
				if !confirmed {
					format := structuredFormat()
					_, _ = fmt.Fprintln(noteWriter(format), "Cancelled.")
					if format != "" {
						return emitDoc(format, deleteDoc{ID: sessionID, Deleted: false, Status: "cancelled"})
					}
					return nil
				}
			}

			// T-1291 — attach --note to ctx BEFORE the registry
			// mutation so the SessionStopped event payload carries the
			// audit note and policy engines can read it from CEL.
			ctx := clinote.WithContext(cmd.Context(), clinote.FromCmd(cmd))

			// T-1292 — synchronous policy gate. Publishes the kit
			// pre_persisted topic with Op=delete and kind=session;
			// any sync subscriber (the kit/runtime/policy engine
			// wired in PersistentPreRunE) vetoes by returning a
			// *policy.PolicyDeniedError, which exit.Code maps to 4
			// via the domain.ErrConflict unwrap. SessionRegistry's
			// Unregister bypasses domain.Service[Session], so the
			// gate has to live in the CLI layer until the registry
			// is restructured.
			//
			// T-1308 — when the session is bound to a workspace, stuff
			// workspace_id into request_attrs so the aps principal
			// resolver can surface the calling profile's workspace role
			// as principal.role. Sessions without a WorkspaceID fall
			// through to the env-fallback path (KIT_POLICY_ROLE).
			attrs := map[string]any{}
			if sess.WorkspaceID != "" {
				attrs["workspace_id"] = sess.WorkspaceID
			}
			ctx, err = policygate.PublishDeletePrePersistedWithAttrs(ctx, "session", sessionID, attrs)
			if err != nil {
				return err
			}
			return deleteSession(ctx, sess)
		},
	}

	cmd.Flags().Bool("force", false, "Force delete without confirmation")
	clinote.AddFlag(cmd) // T-1291

	// T-0654 — session delete tears down tmux + the registry entry; the
	// removal is irreversible at the user level. Idempotent on missing
	// target.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectDestructiveLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)
	kitcli.SetDestructiveToken(cmd)
	cmd.Long += confirmtoken.Help
	// T-0656 — destructive-token confirm already gates the apply path;
	// preview would only restate the session ID being torn down.
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "delete tears down the tmux session and removes its registry entry; the destructive-token confirm flow already gates the apply path, and preview would only restate the session ID."); err != nil {
		panic(err)
	}

	return cmd
}

func deleteSession(ctx context.Context, sess *session.SessionInfo) error {
	if sess.TmuxSocket != "" {
		if err := killTmuxSession(sess); err != nil {
			// Non-benign tmux errors are logged but do not abort
			// the delete — the session is going away in the
			// registry regardless.
			fmt.Fprintf(os.Stderr, "warning: tmux teardown: %v\n", err)
		}
	}

	registry := session.GetRegistry()
	_ = registry.UnregisterWithContext(ctx, sess.ID)

	if format := structuredFormat(); format != "" {
		return emitDoc(format, deleteDoc{ID: sess.ID, Deleted: true})
	}
	fmt.Printf("Session %s deleted\n", sess.ID)
	return nil
}
