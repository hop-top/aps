package capability

import (
	"fmt"
	"io"

	"hop.top/aps/internal/core"
	"hop.top/aps/internal/core/capability"
	"hop.top/aps/internal/styles"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"
)

func newShowCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show <name>",
		Short: "Show capability details",
		Long: `Print the full record for a single capability — name, kind
(builtin vs external), type, on-disk path, description, source URL,
install timestamp, and the set of active links the capability holds.
Builtins resolve from the kit-shipped registry; externals load from
$APS_DATA_PATH/capabilities/<name>/. The trailing block lists every
profile that has the capability linked via aps capability enable.

Read-only: no state mutation. Idempotent.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if f, ok := docFormat(cmd); ok {
				doc, err := loadCapabilityDoc(name)
				if err != nil {
					return err
				}
				return output.Render(cmd.OutOrStdout(), f, doc)
			}
			return runShow(cmd.OutOrStdout(), name)
		},
	}
	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	return cmd
}

func runShow(w io.Writer, name string) error {
	// Check builtin first
	if b, err := capability.GetBuiltin(name); err == nil {
		_, _ = fmt.Fprintln(w, headerStyle.Render(b.Name))
		_, _ = fmt.Fprintln(w)
		_, _ = fmt.Fprintln(w, boldStyle.Render("Kind")+":        "+
			styles.KindBadge("builtin"))
		_, _ = fmt.Fprintln(w, boldStyle.Render("Description")+": "+b.Description)

		profs, _ := core.ProfilesUsingCapability(name)
		if len(profs) > 0 {
			_, _ = fmt.Fprintln(w, boldStyle.Render("Profiles")+":    "+join(profs))
		} else {
			_, _ = fmt.Fprintln(w, boldStyle.Render("Profiles")+":    "+
				dimStyle.Render("none"))
		}
		return nil
	}

	// External
	cap, err := capability.LoadCapability(name)
	if err != nil {
		return fmt.Errorf("capability '%s' not found", name)
	}

	_, _ = fmt.Fprintln(w, headerStyle.Render(cap.Name))
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, boldStyle.Render("Kind")+":        "+
		styles.KindBadge("external"))
	_, _ = fmt.Fprintln(w, boldStyle.Render("Type")+":        "+
		styles.TypeBadge(string(cap.Type)))
	_, _ = fmt.Fprintln(w, boldStyle.Render("Path")+":        "+cap.Path)

	if cap.Description != "" {
		_, _ = fmt.Fprintln(w, boldStyle.Render("Description")+": "+cap.Description)
	}
	if cap.Source != "" {
		_, _ = fmt.Fprintln(w, boldStyle.Render("Source")+":      "+cap.Source)
	}
	if !cap.InstalledAt.IsZero() {
		_, _ = fmt.Fprintln(w, boldStyle.Render("Installed")+":   "+
			cap.InstalledAt.Format("2006-01-02 15:04"))
	}

	if len(cap.Links) > 0 {
		_, _ = fmt.Fprintln(w)
		_, _ = fmt.Fprintln(w, boldStyle.Render(
			fmt.Sprintf("Links (%d)", len(cap.Links))))
		for target, source := range cap.Links {
			_, _ = fmt.Fprintf(w, "  %s -> %s\n", target, dimStyle.Render(source))
		}
	}

	profs, _ := core.ProfilesUsingCapability(name)
	if len(profs) > 0 {
		_, _ = fmt.Fprintln(w)
		_, _ = fmt.Fprintln(w, boldStyle.Render("Profiles")+": "+join(profs))
	}

	return nil
}
