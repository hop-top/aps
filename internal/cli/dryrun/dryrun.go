// Package dryrun renders the plan a write verb returns under --dry-run.
//
// A verb that honours --dry-run calls Preview after it has validated its
// inputs and before its first side effect:
//
//	if done, err := dryrun.Preview(cmd, args, effects...); done {
//		return err
//	}
//
// The plan is kit's cli.Plan, rendered through cli.RenderPlan, so it
// follows --format (json and yaml serialize it, anything else prints
// the plan table).
package dryrun

import (
	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"
)

// Preview renders a plan for cmd when it runs as a dry run and reports
// whether it did. args is the resolved argument map; warnings are
// non-fatal advisories for the operator.
func Preview(cmd *cobra.Command, args map[string]any, effects ...kitcli.Effect) (bool, error) {
	return PreviewWith(cmd, kitcli.Plan{Args: args, Effects: effects})
}

// PreviewWith is Preview for a plan that also carries warnings or
// checked prerequisites.
func PreviewWith(cmd *cobra.Command, plan kitcli.Plan) (bool, error) {
	if !kitcli.IsDryRun(cmd) {
		return false, nil
	}
	return true, kitcli.RenderPlan(cmd, plan)
}

// Effect builds a plan effect. Detail is optional.
func Effect(kind, target string, reversible bool, detail string) kitcli.Effect {
	return kitcli.Effect{Kind: kind, Target: target, Reversible: reversible, Detail: detail}
}
