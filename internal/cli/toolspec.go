package cli

import (
	"fmt"

	"hop.top/kit/go/ai/toolspec"
	speccli "hop.top/kit/go/ai/toolspec/cli"
)

// registerSpec mounts kit's `aps spec` capability-manifest command. Kit owns
// the manifest schema version; the argument below is ignored by kit and kept
// only until the parameter is removed from the API. aps contributes its
// curated error patterns, workflows, and state introspection through
// options; commands and flags come from the live cobra tree.
func registerSpec() error {
	if err := speccli.RegisterSpecCommand(root, toolspec.LatestSchemaVersion,
		speccli.WithErrorPatterns(apsErrorPatterns()),
		speccli.WithWorkflows(apsWorkflows()),
		speccli.WithStateIntrospection(&toolspec.StateIntrospection{
			ConfigCommands: []string{"aps env", "aps version"},
			EnvVars:        []string{"APS_DATA_PATH"},
		}),
	); err != nil {
		return fmt.Errorf("register spec command: %w", err)
	}
	return nil
}

// apsErrorPatterns is the curated set of common aps error strings agents
// hit, paired with the canonical fix. Update this when adding a new
// user-facing error class.
func apsErrorPatterns() []toolspec.ErrorPattern {
	return []toolspec.ErrorPattern{
		{
			Pattern: "unknown command or profile",
			Cause:   "first positional arg is neither a registered subcommand nor an existing profile id",
			Fix:     "run `aps profile list` to see valid ids; verify spelling",
		},
		{
			Pattern: "profile.*not found",
			Cause:   "profile id does not exist in $APS_DATA_PATH/profiles",
			Fix:     "create with `aps profile add <id>` or list existing with `aps profile list`",
		},
		{
			Pattern: "capability '.*' not found on profile",
			Cause:   "profile has no record of the requested capability",
			Fix:     "register with `aps capability add <profile> <capability>` first",
		},
		{
			Pattern: "invalid isolation level",
			Cause:   "profile.yaml specifies an unknown isolation.level value",
			Fix:     "use one of: none, env, worktree (see `aps profile show <id>`)",
		},
		{
			Pattern: "bundle .* not found",
			Cause:   "named bundle missing from registry",
			Fix:     "list with `aps bundle list`; create with `aps bundle create`",
		},
	}
}

// apsWorkflows lists the canonical multi-step sequences agents are expected
// to execute when operating on aps. Steps are ordered; each entry is a
// shell-invocable command line.
func apsWorkflows() []toolspec.Workflow {
	return []toolspec.Workflow{
		{
			Name: "create-and-launch-profile",
			Steps: []string{
				"aps profile add <id>",
				"aps capability add <id> <capability>",
				"aps <id>",
			},
		},
		{
			Name: "run-command-as-profile",
			Steps: []string{
				"aps profile list",
				"aps <profile-id> <command> [args...]",
			},
		},
		{
			Name: "register-adapter",
			Steps: []string{
				"aps adapter list",
				"aps adapter register <name>",
				"aps adapter exec <name> <action>",
			},
		},
		{
			Name: "upgrade-self",
			Steps: []string{
				"aps upgrade --quiet",
				"aps upgrade --auto",
			},
		},
	}
}

func init() {
	if err := registerSpec(); err != nil {
		panic(err)
	}
}
