package skill

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	kitcli "hop.top/kit/go/console/cli"

	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/cli/listing"
	"hop.top/aps/internal/core/interp"
	"hop.top/aps/internal/skills"
	"hop.top/aps/internal/styles"
	"hop.top/kit/go/console/output"
	"hop.top/kit/go/console/progress"
)

// skillSummaryRow is the table row shape for `aps skill list` (T-0440).
//
// Description is truncated to keep the table scannable; JSON/YAML
// formats keep the full string by reading from the raw skill instead.
// Scripts is the count of files under <skill>/scripts/ — gives quick
// signal for which skills carry executable runners vs. instructions.
type skillSummaryRow struct {
	Name        string `table:"NAME,priority=10"        json:"name"        yaml:"name"`
	Description string `table:"DESCRIPTION,priority=8"  json:"description" yaml:"description"`
	Source      string `table:"SOURCE,priority=7"       json:"source"      yaml:"source"`
	Profile     string `table:"PROFILE,priority=6"      json:"profile"     yaml:"profile"`
	Scripts     int    `table:"SCRIPTS,priority=4"      json:"scripts"     yaml:"scripts"`
}

const skillDescriptionWidth = 60

// NewSkillCmd creates the skill command group.
func NewSkillCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skill",
		Short: "Manage Agent Skills",
		Long:  `Manage Agent Skills - discover, install, run, and configure skills for your profiles.`,
	}

	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newShowCmd())
	cmd.AddCommand(newInstallCmd())
	cmd.AddCommand(newValidateCmd())
	cmd.AddCommand(newRunCmd())
	cmd.AddCommand(newStatsCmd())
	cmd.AddCommand(newSuggestCmd())

	return cmd
}

// newListCmd creates the 'skill list' command.
//
// T-0440 audit: the pre-uplift command exposed --profile and --verbose
// only. --verbose is dropped — kit/output's table renderer carries
// column priorities so narrow terminals already drop low-value
// columns; the JSON/YAML formats expose every field. Per the T-0427
// convention the surviving filters are --profile (inherits from the
// --profile global) and --source (set membership over the source
// label: Profile / Global / User / Claude Code / Cursor / …).
func newListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List available skills",
		Long:  `List all skills available in configured skill directories.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			profileID := globals.Profile()
			sourceFilter, _ := cmd.Flags().GetString("source")

			cfg := skills.DefaultConfig()
			registry := skills.NewRegistry(profileID, cfg.SkillSources, cfg.AutoDetectIDEPaths)
			if err := registry.Discover(); err != nil {
				return fmt.Errorf("failed to discover skills: %w", err)
			}

			rows := buildSkillRows(registry, profileID)
			pred := listing.All(
				listing.MatchString(func(r skillSummaryRow) string { return r.Source }, sourceFilter),
			)
			rows = listing.Filter(rows, pred)

			format := globals.Format()
			if len(rows) == 0 && (format == "" || format == "table") {
				fmt.Println(styles.Dim.Render("No skills found."))
				fmt.Println()
				fmt.Println(styles.Dim.Render("To install skills:"))
				fmt.Println(styles.Dim.Render("  aps skill install <path> [--global]"))
				return nil
			}

			return listing.RenderList(os.Stdout, format, rows)
		},
	}

	cmd.Flags().String("source", "",
		"Filter by source label (Profile, Global, User, Claude Code, Cursor, Zed, VS Code, Windsurf)")
	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	return cmd
}

// buildSkillRows projects the registry's discovered skills into table
// rows. Description is right-truncated to skillDescriptionWidth so a
// 120-col terminal still fits Source + Profile + Scripts on one line;
// JSON/YAML callers see the full description (kit/output uses the json
// tag, not the truncated table cell).
func buildSkillRows(registry *skills.Registry, profileID string) []skillSummaryRow {
	all := registry.List()
	rows := make([]skillSummaryRow, 0, len(all))
	for _, s := range all {
		desc := s.Description
		if n := skillDescriptionWidth; len(desc) > n {
			desc = desc[:n-1] + "…"
		}
		scripts, _ := s.ListScripts()
		rows = append(rows, skillSummaryRow{
			Name:        s.Name,
			Description: desc,
			Source:      registry.SourceLabel(s.SourcePath),
			Profile:     profileID,
			Scripts:     len(scripts),
		})
	}
	return rows
}

// newShowCmd creates the 'skill show' command.
func newShowCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show <skill-name>",
		Short: "Show detailed skill information",
		Long: `Show the full SKILL.md metadata for a single discovered skill:
name, description, license, compatibility tag, arbitrary metadata
fields, on-disk location, the resolving skill source, the list of
scripts under scripts/, the list of references, and a preview of
the instructional body (first 500 chars).

Skill discovery uses the same registry as aps skill list — the
--profile global selects which profile's configured skill sources
are scanned. Read-only: no skill content is modified. Idempotent.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			skillName := args[0]
			w := cmd.OutOrStdout()

			// --profile is a persistent global (root.go Globals);
			// inherited rather than redeclared locally (T-0648).
			profileID := globals.Profile()

			// Load config
			cfg := skills.DefaultConfig()

			// Create registry
			registry := skills.NewRegistry(profileID, cfg.SkillSources, cfg.AutoDetectIDEPaths)

			// Discover skills
			if err := registry.Discover(); err != nil {
				return fmt.Errorf("failed to discover skills: %w", err)
			}

			// Get skill
			skill, found := registry.Get(skillName)
			if !found {
				return fmt.Errorf("skill '%s' not found", skillName)
			}

			scripts, _ := skill.ListScripts()
			refs, _ := skill.ListReferences()

			if format := docFormat(cmd); format != "" {
				doc := skillShowDoc{
					Name:          skill.Name,
					Description:   skill.Description,
					License:       skill.License,
					Compatibility: skill.Compatibility,
					Metadata:      map[string]string{},
					Location:      skill.BasePath,
					Source:        skill.SourcePath,
					Scripts:       append([]string{}, scripts...),
					References:    []skillRefDoc{},
					Instructions:  strings.TrimSpace(skill.BodyContent),
				}
				for k, v := range skill.Metadata {
					doc.Metadata[k] = v
				}
				for _, ref := range refs {
					rd := skillRefDoc{Name: ref}
					if info, _ := os.Stat(skill.GetReferencePath(ref)); info != nil {
						rd.Bytes = info.Size()
					}
					doc.References = append(doc.References, rd)
				}
				return renderDoc(w, format, doc)
			}

			// Display details
			_, _ = fmt.Fprintf(w, "Name:          %s\n", skill.Name)
			_, _ = fmt.Fprintf(w, "Description:   %s\n", skill.Description)
			if skill.License != "" {
				_, _ = fmt.Fprintf(w, "License:       %s\n", skill.License)
			}
			if skill.Compatibility != "" {
				_, _ = fmt.Fprintf(w, "Compatibility: %s\n", skill.Compatibility)
			}
			if len(skill.Metadata) > 0 {
				_, _ = fmt.Fprintln(w, "Metadata:")
				for k, v := range skill.Metadata {
					_, _ = fmt.Fprintf(w, "  %s: %s\n", k, v)
				}
			}
			_, _ = fmt.Fprintf(w, "\nLocation:      %s\n", skill.BasePath)
			_, _ = fmt.Fprintf(w, "Source:        %s\n", skill.SourcePath)

			// List scripts
			if len(scripts) > 0 {
				_, _ = fmt.Fprintln(w, "\nScripts:")
				for _, script := range scripts {
					_, _ = fmt.Fprintf(w, "  • %s\n", script)
				}
			}

			// List references
			if len(refs) > 0 {
				_, _ = fmt.Fprintln(w, "\nReferences:")
				for _, ref := range refs {
					refPath := skill.GetReferencePath(ref)
					info, _ := os.Stat(refPath)
					size := ""
					if info != nil {
						size = fmt.Sprintf(" (%d bytes)", info.Size())
					}
					_, _ = fmt.Fprintf(w, "  • %s%s\n", ref, size)
				}
			}

			// Show body content preview (first 500 chars)
			if skill.BodyContent != "" {
				_, _ = fmt.Fprintln(w, "\nInstructions (preview):")
				preview := skill.BodyContent
				if len(preview) > 500 {
					preview = preview[:500] + "..."
				}
				_, _ = fmt.Fprintln(w, strings.TrimSpace(preview))
			}

			return nil
		},
	}

	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

// newInstallCmd creates the 'skill install' command.
func newInstallCmd() *cobra.Command {
	var global bool

	cmd := &cobra.Command{
		Use:   "install <path>",
		Short: "Install a skill",
		Long:  `Install a skill from a local directory or archive.`,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sourcePath := args[0]
			// --profile is a persistent global (T-0648).
			profileID := globals.Profile()

			// Validate source
			if _, err := os.Stat(sourcePath); os.IsNotExist(err) {
				return fmt.Errorf("source path does not exist: %s", sourcePath)
			}

			// Parse skill to validate
			skill, err := skills.ParseSkill(sourcePath)
			if err != nil {
				return fmt.Errorf("invalid skill: %w", err)
			}

			// Determine target directory
			var targetBase string
			if global {
				targetBase = skills.NewSkillPaths("").GlobalPath
			} else {
				if profileID == "" {
					return fmt.Errorf("--profile is required when not using --global")
				}
				targetBase = skills.NewSkillPaths(profileID).ProfilePath
			}

			targetPath := filepath.Join(targetBase, skill.Name)

			// Check if already exists
			if _, err := os.Stat(targetPath); err == nil {
				return fmt.Errorf("skill '%s' already exists at %s", skill.Name, targetPath)
			}

			// Create target directory
			if err := os.MkdirAll(targetBase, 0o750); err != nil {
				return fmt.Errorf("failed to create target directory: %w", err)
			}

			ctx := cmd.Context()
			r := progress.FromContext(ctx)
			r.Emit(ctx, progress.Event{Phase: "install", Item: skill.Name})
			if err := copyDir(sourcePath, targetPath); err != nil {
				okFalse := false
				r.Emit(ctx, progress.Event{Phase: "install", Item: skill.Name, OK: &okFalse})
				return fmt.Errorf("failed to copy skill: %w", err)
			}
			okTrue := true
			r.Emit(ctx, progress.Event{Phase: "install", Item: skill.Name, OK: &okTrue})

			if format := docFormat(cmd); format != "" {
				scope := "profile"
				if global {
					scope = "global"
				}
				return renderDoc(cmd.OutOrStdout(), format, skillInstallDoc{
					Name: skill.Name, Path: targetPath, Installed: true, Scope: scope,
				})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "✓ Installed skill '%s' to %s\n", skill.Name, targetPath)
			return nil
		},
	}

	cmd.Flags().BoolVar(&global, "global", false, "Install to global skills directory")
	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyNo)
	// T-0656 — install copies the skill directory into the user or
	// global skills dir; the destination is a pure function of --global
	// and the skill's manifest name.
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "install copies the skill directory into the user or global skills dir; the destination path is fully determined by --global and the skill manifest name."); err != nil {
		panic(err)
	}

	return cmd
}

// newValidateCmd creates the 'skill validate' command.
func newValidateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "validate <path>",
		Short: "Validate a skill",
		Long:  `Validate that a skill directory follows the Agent Skills specification.`,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			skillPath := args[0]
			w := cmd.OutOrStdout()
			format := docFormat(cmd)

			skill, err := skills.ParseSkill(skillPath)
			if err != nil {
				if format != "" {
					if rerr := renderDoc(w, format, skillValidateDoc{Path: skillPath, Error: err.Error()}); rerr != nil {
						return rerr
					}
				} else {
					_, _ = fmt.Fprintf(w, "✗ Invalid skill: %v\n", err)
				}
				return fmt.Errorf("validate skill %q: %w", skillPath, err)
			}

			if format != "" {
				return renderDoc(w, format, skillValidateDoc{
					Path: skillPath, Valid: true, Name: skill.Name, Description: skill.Description,
				})
			}

			_, _ = fmt.Fprintln(w, "✓ Valid Agent Skill")
			_, _ = fmt.Fprintf(w, "  Name:        %s\n", skill.Name)
			_, _ = fmt.Fprintf(w, "  Description: %s\n", skill.Description)
			return nil
		},
	}
	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

// newRunCmd creates the 'skill run' command.
func newRunCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run <skill-name> -- <script> [args...]",
		Short: "Run a skill script",
		Long:  `Execute a script from a skill.`,
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// --profile is a persistent global (T-0648).
			profileID := globals.Profile()
			return runSkillScript(cmd.Context(), profileID, args, cmd.ArgsLenAtDash(), cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}

	// Skill scripts run external commands — interactive-band per kit's
	// 6-tier ladder (covers exec-and-stream).
	kitcli.SetSideEffect(cmd, kitcli.SideEffectInteractive)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyNo)

	return cmd
}

func runSkillScript(ctx context.Context, profileID string, args []string, dashIdx int, stdin io.Reader, stdout, stderr io.Writer) error {
	if dashIdx == -1 {
		return fmt.Errorf("missing '--' separator\nUsage: aps skill run <skill-name> -- <script> [args...]")
	}
	if dashIdx != 1 {
		return fmt.Errorf("expected exactly one skill name before '--'")
	}

	skillName := args[0]
	commandArgs := args[dashIdx:]
	if len(commandArgs) == 0 {
		return fmt.Errorf("no script specified")
	}

	scriptName := commandArgs[0]
	if err := skills.ValidateScriptName(scriptName); err != nil {
		return fmt.Errorf("invalid script name %q: %w", scriptName, err)
	}

	cfg := skills.DefaultConfig()
	registry := skills.NewRegistry(profileID, cfg.SkillSources, cfg.AutoDetectIDEPaths)
	if err := registry.Discover(); err != nil {
		return fmt.Errorf("failed to discover skills: %w", err)
	}

	skill, found := registry.Get(skillName)
	if !found {
		return fmt.Errorf("skill %q not found: %w", skillName, os.ErrNotExist)
	}

	r := progress.FromContext(ctx)
	r.Emit(ctx, progress.Event{Phase: "exec", Item: scriptName})

	executor := skills.NewExecutor(cfg)
	_, err := executor.Execute(ctx, skills.ExecuteRequest{
		ProfileID:  profileID,
		Protocol:   "cli",
		Skill:      skill,
		ScriptName: scriptName,
		Args:       commandArgs[1:],
		Stdin:      stdin,
		Stdout:     stdout,
		Stderr:     stderr,
	})
	if err != nil {
		okFalse := false
		r.Emit(ctx, progress.Event{Phase: "exit", Item: scriptName, OK: &okFalse})
		return skillScriptRunError(skillName, scriptName, err)
	}

	okTrue := true
	r.Emit(ctx, progress.Event{Phase: "exit", Item: scriptName, OK: &okTrue})
	return nil
}

func skillScriptCommand(scriptName, scriptPath string, args []string) (string, []string, error) {
	ext := strings.ToLower(filepath.Ext(scriptName))
	prog, lead, err := interp.Resolve(ext, scriptPath)
	if err != nil {
		return "", nil, fmt.Errorf("skill script %q: %w", scriptName, err)
	}
	return prog, append(lead, args...), nil
}

func skillScriptRunError(skillName, scriptName string, err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return &output.Error{
			Code:     output.CodeGeneric,
			Message:  fmt.Sprintf("skill %q script %q failed: %v", skillName, scriptName, err),
			ExitCode: exitErr.ExitCode(),
		}
	}
	return fmt.Errorf("run skill %q script %q: %w", skillName, scriptName, err)
}

// newSuggestCmd creates the 'skill suggest' command.
func newSuggestCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "suggest",
		Short: "Suggest IDE skill paths to configure",
		Long:  `Detect IDE/TDE skill directories and suggest adding them to configuration.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// --profile is a persistent global (T-0648).
			profileID := globals.Profile()
			paths := skills.NewSkillPaths(profileID)
			suggestions := paths.SuggestIDEPaths()
			w := cmd.OutOrStdout()

			if format := docFormat(cmd); format != "" {
				return renderDoc(w, format, skillSuggestDoc{Suggestions: append([]string{}, suggestions...)})
			}

			if len(suggestions) == 0 {
				_, _ = fmt.Fprintln(w, "No IDE skill paths detected.")
				return nil
			}

			_, _ = fmt.Fprintln(w, "Detected IDE skill paths:")
			_, _ = fmt.Fprintln(w)
			for _, path := range suggestions {
				_, _ = fmt.Fprintf(w, "  %s\n", path)
			}
			_, _ = fmt.Fprintln(w)
			_, _ = fmt.Fprintln(w, "To add these paths, update ~/.config/aps/config.yaml:")
			_, _ = fmt.Fprintln(w)
			_, _ = fmt.Fprintln(w, "skill_sources:")
			for _, path := range suggestions {
				_, _ = fmt.Fprintf(w, "  - %s\n", path)
			}

			return nil
		},
	}

	kitcli.SetSideEffect(cmd, kitcli.SideEffectRead)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)

	return cmd
}

// copyDir recursively copies a directory.
func copyDir(src, dst string) error {
	if err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(src, path)
		if err != nil {
			return fmt.Errorf("resolve relative path for %q: %w", path, err)
		}

		dstPath := filepath.Join(dst, relPath)

		if info.IsDir() {
			if err := os.MkdirAll(dstPath, info.Mode()); err != nil {
				return fmt.Errorf("create directory %q: %w", dstPath, err)
			}
			return nil
		}

		// Copy file
		input, err := os.ReadFile(path) //nolint:gosec // copying validated skill directory tree
		if err != nil {
			return fmt.Errorf("read file %q: %w", path, err)
		}

		if err := os.WriteFile(dstPath, input, info.Mode()); err != nil { //nolint:gosec // destination path stays under validated target directory
			return fmt.Errorf("write file %q: %w", dstPath, err)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("walk source directory %q: %w", src, err)
	}
	return nil
}
