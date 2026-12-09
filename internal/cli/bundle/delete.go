package bundle

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"
	"hop.top/aps/internal/cli/confirmtoken"
	kitcli "hop.top/kit/go/console/cli"

	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/dryrun"
	"hop.top/aps/internal/cli/prompt"
	corebundle "hop.top/aps/internal/core/bundle"
)

func newDeleteCmd() *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a user-defined bundle (refuses on built-ins)",
		Long: `Remove the user bundle file at aps/bundles/<name>.yaml under
the user config directory. The command refuses to touch built-in
bundles — if the named bundle is a built-in with no user override,
it suggests aps bundle edit to create an override first. The user
is prompted for confirmation unless --force is passed.

Destructive: the user bundle YAML file is removed irreversibly.
The destructive-token confirmation flow gates the apply path;
--dry-run prints the plan and removes nothing, without the token or
the prompt. Idempotent on already-absent records — re-running on
a missing user bundle reports the bundle as not found.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDelete(cmd, args[0], force)
		},
	}

	cmd.Flags().BoolVar(&force, "force", false,
		"Skip confirmation prompt")
	clinote.AddFlag(cmd) // T-1291

	// T-0654 — bundle delete removes the user-bundle file on disk;
	// irreversible local mutation. Delete-by-name is idempotent.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectDestructiveLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)
	kitcli.SetDestructiveToken(cmd)
	cmd.Long += confirmtoken.Help
	return cmd
}

func runDelete(cmd *cobra.Command, name string, force bool) error {
	path, err := userBundlePath(name)
	if err != nil {
		return err
	}

	if _, err := os.Stat(path); os.IsNotExist(err) {
		// Not a user bundle — check if it's a built-in.
		if isBuiltin(name) {
			return fmt.Errorf(
				"cannot delete built-in bundle; use 'aps bundle edit' to create a user override")
		}
		return fmt.Errorf("bundle %q not found", name)
	}

	if done, err := dryrun.Preview(cmd,
		map[string]any{"name": name},
		dryrun.Effect("delete", path, false, "removes the user bundle file"),
	); done {
		return dryrun.Wrap(err)
	}

	if !force {
		confirmed, err := prompt.Confirm(
			fmt.Sprintf("Delete user bundle %q at %s?", name, path), "--force")
		if err != nil {
			return err
		}
		if !confirmed {
			return docOut(cmd,
				func() any { return bundleDeleteDoc{Name: name, Path: path} },
				func(w io.Writer) { _, _ = fmt.Fprintln(w, dimStyle.Render("Aborted.")) })
		}
	}

	if err := os.Remove(path); err != nil {
		return fmt.Errorf("failed to delete bundle file: %w", err)
	}

	return docOut(cmd,
		func() any { return bundleDeleteDoc{Name: name, Path: path, Deleted: true} },
		func(w io.Writer) { _, _ = fmt.Fprintf(w, "%s bundle %q\n", successStyle.Render("Deleted"), name) })
}

func isBuiltin(name string) bool {
	builtins, err := corebundle.LoadBuiltins()
	if err != nil {
		return false
	}
	for _, b := range builtins {
		if b.Name == name {
			return true
		}
	}
	return false
}
