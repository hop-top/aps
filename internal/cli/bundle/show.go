package bundle

import (
	"fmt"

	"gopkg.in/yaml.v3"
	corebundle "hop.top/aps/internal/core/bundle"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"
)

func newShowCmd() *cobra.Command {
	var resolved bool

	cmd := &cobra.Command{
		Use:   "show <name>",
		Short: "Print full bundle definition as YAML",
		Long: `Print the full bundle definition as YAML — name, version,
description, tags, member capabilities, and any extends/inherits
chain. The lookup resolves through the same registry that aps
bundle list uses: user overrides at aps/bundles/<name>.yaml under
the user config directory win over built-ins shipped with the
binary. Pass --resolved to apply the inheritance chain and print
the merged result instead of the raw record.
--format json prints the same record as one JSON object; yaml (and
the default) print the YAML shown here.

Read-only: no state mutation. Idempotent.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runShow(cmd, args[0], resolved)
		},
	}

	cmd.Flags().BoolVar(&resolved, "resolved", false,
		"Apply inheritance and print merged result")

	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	return cmd
}

func runShow(cmd *cobra.Command, name string, resolved bool) error {
	reg, err := corebundle.NewRegistry()
	if err != nil {
		return fmt.Errorf("failed to load bundle registry: %w", err)
	}

	b, err := reg.Get(name)
	if err != nil {
		return err
	}

	var target interface{}

	if resolved {
		rb, err := corebundle.Resolve(*b, reg, corebundle.ProfileContext{})
		if err != nil {
			return fmt.Errorf("failed to resolve bundle %q: %w", name, err)
		}
		target = rb
	} else {
		target = b
	}

	data, err := yaml.Marshal(target)
	if err != nil {
		return fmt.Errorf("failed to marshal bundle: %w", err)
	}

	// The bundle types carry yaml tags only, so a json document is built
	// from the same yaml projection: the keys are the ones the yaml
	// output and the bundle files use.
	if f, ok := docFormat(cmd); ok && f == output.JSON {
		var doc map[string]any
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("failed to project bundle: %w", err)
		}
		return output.Render(cmd.OutOrStdout(), f, doc)
	}

	_, _ = fmt.Fprint(cmd.OutOrStdout(), string(data))
	return nil
}
