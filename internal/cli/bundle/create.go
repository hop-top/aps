package bundle

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"hop.top/aps/internal/cli/clinote"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
)

const scaffoldTemplate = `name: %s
description: ""
version: "1.0"
capabilities: []
`

func newCreateCmd() *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Scaffold a new bundle file in the user bundle directory",
		Long: `Scaffold a new bundle YAML file at aps/bundles/<name>.yaml
under the user config directory. The scaffold is a minimal stub
with name, empty description, version "1.0", and an empty
capabilities list — ready to be hand-edited or passed to aps
bundle edit. The directory is created on demand.

By default the command refuses to overwrite an existing file at
that path; pass --force to replace it. Pair with aps bundle edit
to open the new file in $EDITOR, or aps bundle validate to check
the YAML once populated. --dry-run is opted out because the
destination is a pure function of the name argument.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCreate(cmd, args[0], force)
		},
	}

	cmd.Flags().BoolVar(&force, "force", false,
		"Overwrite existing bundle file")
	clinote.AddFlag(cmd) // T-1291

	// `create` mints new state; with --force it overwrites in-place
	// (idempotent on the same input). Mark Conditional to capture both.
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)
	// T-0656 — create writes a fresh bundle file at the canonical user
	// path; preview would only print the destination path that's a
	// pure function of the name argument.
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "create writes a new bundle file to a canonical path derived from the name argument; previewing would print a destination already implied by the input."); err != nil {
		panic(err)
	}
	return cmd
}

func runCreate(cmd *cobra.Command, name string, force bool) error {
	dest, err := userBundlePath(name)
	if err != nil {
		return err
	}

	if !force {
		if _, err := os.Stat(dest); err == nil {
			return fmt.Errorf("bundle file already exists: %s (use --force to overwrite)", dest)
		}
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("failed to create bundle directory: %w", err)
	}

	content := fmt.Sprintf(scaffoldTemplate, name)
	if err := os.WriteFile(dest, []byte(content), 0o644); err != nil {
		return fmt.Errorf("failed to write bundle file: %w", err)
	}

	return docOut(cmd,
		func() any { return bundleFileDoc{Name: name, Source: "user", Path: dest, Created: true} },
		func(w io.Writer) { _, _ = fmt.Fprintf(w, "%s %s\n", successStyle.Render("Created"), dest) })
}

// userBundlePath returns the canonical path for a user bundle by name.
func userBundlePath(name string) (string, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("failed to determine user config dir: %w", err)
	}
	return filepath.Join(configDir, "aps", "bundles", name+".yaml"), nil
}
