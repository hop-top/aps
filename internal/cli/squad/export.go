package squad

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
	"hop.top/aps/internal/cli/clinote"
	"hop.top/aps/internal/cli/globals"
	"hop.top/aps/internal/core"
	coresquad "hop.top/aps/internal/core/squad"
	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"
	"hop.top/kit/go/runtime/domain"
)

const (
	archiveFormatTarGz = "tar.gz"
	archiveFormatYAML  = "yaml"

	importActionCreate    = "create"
	importActionUpdate    = "update"
	importActionOverwrite = "overwrite"

	profileBundleSuffix = ".aps-profile.yaml"
)

type exportResult struct {
	SquadID       string   `json:"squad_id"       yaml:"squad_id"`
	ArchiveFormat string   `json:"archive_format" yaml:"archive_format"`
	Path          string   `json:"path"           yaml:"path"`
	Bytes         int      `json:"bytes"          yaml:"bytes"`
	Profiles      []string `json:"profiles"       yaml:"profiles"`
}

type importProfileAction struct {
	ID     string `json:"id"     yaml:"id"`
	Action string `json:"action" yaml:"action"`
}

type importResult struct {
	Source      string                `json:"source"          yaml:"source"`
	DryRun      bool                  `json:"dry_run"         yaml:"dry_run"`
	SquadID     string                `json:"squad_id"        yaml:"squad_id"`
	SquadAction string                `json:"squad_action"    yaml:"squad_action"`
	Squad       *squadRecord          `json:"squad,omitempty" yaml:"squad,omitempty"`
	Profiles    []importProfileAction `json:"profiles"        yaml:"profiles"`
}

type plannedProfile struct {
	id         string
	action     string
	bundlePath string
	record     *core.Profile
}

type importPlan struct {
	source      string
	squad       coresquad.Squad
	squadAction string
	profiles    []plannedProfile
}

func newExportCmd() *cobra.Command {
	var outPath string
	var archiveFormat string

	cmd := &cobra.Command{
		Use:   "export <id>",
		Short: "Export a squad and its member profiles",
		Long: `Export a squad definition and all of its member profiles as a
portable bundle file that another aps install can load via aps squad
import. Secret values live in per-profile secrets.env files and are
never included in exported bundles.

--archive-format selects the output packaging: tar.gz (default, a
gzip tarball containing squad-bundle.yaml) or yaml (a plain YAML
bundle document). Invalid values fail with exit code 2.

--out overrides the destination file path. When omitted, export
writes "<id>.tar.gz" for tar.gz or "<id>.squad-bundle.yaml" for yaml
in the current working directory. Pass "--out -" to stream the raw
bundle bytes directly to stdout.

Local write to the chosen output path. Idempotent: re-running writes
the current squad and member profiles to the destination. --dry-run
is opted out because previewing would only restate the destination
path. With --format json|yaml (when writing to a file), export emits
a structured summary of the written bundle.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runExport(cmd.OutOrStdout(), formatOf(cmd), args[0], outPath, archiveFormat)
		},
	}

	cmd.Flags().StringVar(&outPath, "out", "", "Destination path, or '-' for stdout (default: <id>.tar.gz or <id>.squad-bundle.yaml)")
	cmd.Flags().StringVar(&archiveFormat, "archive-format", archiveFormatTarGz, "Bundle archive format: tar.gz or yaml")

	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyYes)
	kitcli.OptOutDryRun(cmd)
	if err := kitcli.SetDryRunRationale(cmd, "export writes a portable squad bundle under a path derived from the squad ID or --out; previewing would only restate the destination path."); err != nil {
		panic(err)
	}

	return cmd
}

func newImportCmd() *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:   "import <path>",
		Short: "Import a squad bundle or directory",
		Long: `Import a squad and its member profiles from a portable bundle or
directory into the local aps data store. Supported inputs:

  - A .tar.gz or .tgz archive produced by aps squad export.
  - A .yaml or .yml bundle produced by aps squad export --archive-format yaml.
  - A directory containing squad.yaml and optional profiles/*.aps-profile.yaml
    profile bundles.

Squad and profile identifiers are validated before any file is written
or replaced. Secret values are never imported; profiles receive fresh
default secrets.env files that the operator populates separately.

By default, import fails if the squad or any bundled profile already
exists. Pass --force to overwrite existing bundled profiles and update
the existing squad in place while preserving its created_at timestamp.
Honors the global --dry-run flag to validate the bundle and print
planned profile and squad actions without writing to disk. Use --note
to attach an audit reason that flows into profile creation events.
With --format json|yaml, import emits a structured summary.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			ctx = clinote.WithContext(ctx, clinote.FromCmd(cmd))
			return runImport(ctx, cmd.OutOrStdout(), formatOf(cmd), args[0], force, globals.DryRun())
		},
	}

	cmd.Flags().BoolVar(&force, "force", false, "Overwrite existing bundled profiles and update an existing squad in place")
	clinote.AddFlag(cmd)

	kitcli.SetSideEffect(cmd, kitcli.SideEffectWriteLocal)
	kitcli.SetIdempotency(cmd, kitcli.IdempotencyConditional)

	return cmd
}

func runExport(w io.Writer, format, id, outPath, archiveFormat string) error {
	af := strings.ToLower(strings.TrimSpace(archiveFormat))
	if af == "" {
		af = archiveFormatTarGz
	}
	if af != archiveFormatTarGz && af != archiveFormatYAML {
		return &output.Error{
			Code:         output.CodeUsage,
			Message:      fmt.Sprintf("invalid --archive-format %q: expected %s or %s", archiveFormat, archiveFormatTarGz, archiveFormatYAML),
			SuggestedFix: fmt.Sprintf("use --archive-format %s or --archive-format %s", archiveFormatTarGz, archiveFormatYAML),
			ExitCode:     2,
		}
	}

	resolved, err := defaultManager.Resolve(id)
	if err != nil {
		return fmt.Errorf("get squad %q: %w", id, err)
	}

	var data []byte
	if af == archiveFormatYAML {
		data, err = coresquad.ExportYAML(defaultManager, id)
	} else {
		data, err = coresquad.Export(defaultManager, id)
	}
	if err != nil {
		return fmt.Errorf("export squad %q: %w", id, err)
	}

	if outPath == "" {
		if af == archiveFormatYAML {
			outPath = id + ".squad-bundle.yaml"
		} else {
			outPath = id + ".tar.gz"
		}
	}

	if outPath == "-" {
		if _, err := w.Write(data); err != nil {
			return fmt.Errorf("write squad bundle to stdout: %w", err)
		}
		return nil
	}

	if parent := filepath.Dir(outPath); parent != "" && parent != "." {
		if err := os.MkdirAll(parent, 0o755); err != nil { // #nosec G301 -- squad bundle contains no secrets
			return fmt.Errorf("create output directory %q: %w", parent, err)
		}
	}
	if err := os.WriteFile(outPath, data, 0o644); err != nil { // #nosec G306 -- squad bundle contains no secrets
		return fmt.Errorf("write squad bundle %q: %w", outPath, err)
	}

	profiles := make([]string, len(resolved.EffectiveMembers))
	copy(profiles, resolved.EffectiveMembers)
	if structured(format) {
		return renderStructured(w, format, exportResult{
			SquadID:       id,
			ArchiveFormat: af,
			Path:          outPath,
			Bytes:         len(data),
			Profiles:      profiles,
		})
	}

	_, _ = fmt.Fprintf(w, "Exported squad %q to %s (%s, %d profile(s), %d bytes)\n", id, outPath, af, len(profiles), len(data))
	return nil
}

func runImport(ctx context.Context, w io.Writer, format, sourcePath string, force, dryRun bool) error {
	plan, err := loadImportPlan(sourcePath, force)
	if err != nil {
		return err
	}

	if dryRun {
		return renderImportResult(w, format, plan, &plan.squad, true)
	}

	saved, err := applyImportPlan(ctx, plan, force)
	if err != nil {
		return err
	}
	return renderImportResult(w, format, plan, saved, false)
}

func loadImportPlan(sourcePath string, force bool) (*importPlan, error) {
	info, err := os.Stat(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("stat import path %q: %w", sourcePath, err)
	}
	if info.IsDir() {
		return loadDirImportPlan(sourcePath, force)
	}
	return loadFileImportPlan(sourcePath, force)
}

func loadFileImportPlan(sourcePath string, force bool) (*importPlan, error) {
	lower := strings.ToLower(sourcePath)
	var isTarGz bool
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		isTarGz = true
	case strings.HasSuffix(lower, ".yaml"), strings.HasSuffix(lower, ".yml"):
		isTarGz = false
	default:
		return nil, &output.Error{
			Code:         output.CodeUsage,
			Message:      fmt.Sprintf("unsupported import path %q: expected a directory, .tar.gz/.tgz archive, or .yaml/.yml bundle", sourcePath),
			SuggestedFix: "pass a .tar.gz/.tgz archive, a .yaml/.yml squad bundle, or a directory containing squad.yaml",
			ExitCode:     2,
		}
	}

	bundle, err := openAndImportBundle(sourcePath, isTarGz)
	if err != nil {
		return nil, err
	}
	if err := coresquad.ValidateExportBundle(bundle); err != nil {
		return nil, fmt.Errorf("validate bundle %q: %w", sourcePath, err)
	}

	planned := make([]plannedProfile, 0, len(bundle.Profiles))
	for _, p := range bundle.Profiles {
		action, err := profileImportAction(p.ID, force)
		if err != nil {
			return nil, err
		}
		planned = append(planned, plannedProfile{
			id:     p.ID,
			action: action,
			record: p,
		})
	}

	squadAction, err := squadImportAction(bundle.Squad.ID, force)
	if err != nil {
		return nil, err
	}

	s := bundle.Squad
	if s.ExitCondition != nil && s.ExitCondition.SquadID == "" {
		s.ExitCondition.SquadID = s.ID
	}

	return &importPlan{
		source:      sourcePath,
		squad:       s,
		squadAction: squadAction,
		profiles:    planned,
	}, nil
}

func loadDirImportPlan(dirPath string, force bool) (*importPlan, error) {
	squadPath := filepath.Join(dirPath, "squad.yaml")
	squadData, err := readLimitedFile(squadPath)
	if err != nil {
		return nil, fmt.Errorf("read squad manifest %q: %w", squadPath, err)
	}

	var s coresquad.Squad
	if err := yaml.Unmarshal(squadData, &s); err != nil {
		return nil, fmt.Errorf("parse squad manifest %q: %w", squadPath, err)
	}
	if err := coresquad.ValidateSquadID(s.ID); err != nil {
		return nil, fmt.Errorf("validate squad manifest %q: %w", squadPath, err)
	}
	if s.Name == "" {
		return nil, fmt.Errorf("validate squad manifest %q: squad name is required", squadPath)
	}
	if err := s.Type.Validate(); err != nil {
		return nil, fmt.Errorf("validate squad manifest %q: %w", squadPath, err)
	}
	if err := s.ValidateComposition(); err != nil {
		return nil, fmt.Errorf("validate squad manifest %q: %w", squadPath, err)
	}
	if s.ExitCondition != nil && s.ExitCondition.SquadID == "" {
		s.ExitCondition.SquadID = s.ID
	}

	planned, err := loadDirProfileBundles(filepath.Join(dirPath, "profiles"), force)
	if err != nil {
		return nil, err
	}

	squadAction, err := squadImportAction(s.ID, force)
	if err != nil {
		return nil, err
	}

	return &importPlan{
		source:      dirPath,
		squad:       s,
		squadAction: squadAction,
		profiles:    planned,
	}, nil
}

func loadDirProfileBundles(profilesDir string, force bool) ([]plannedProfile, error) {
	entries, err := os.ReadDir(profilesDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read profiles directory %q: %w", profilesDir, err)
	}

	planned := make([]plannedProfile, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), profileBundleSuffix) {
			continue
		}
		bundlePath := filepath.Join(profilesDir, entry.Name())
		pID, err := validateProfileBundleFile(bundlePath)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[pID]; dup {
			return nil, fmt.Errorf("duplicate profile ID %q in %q", pID, profilesDir)
		}
		seen[pID] = struct{}{}

		action, err := profileImportAction(pID, force)
		if err != nil {
			return nil, err
		}
		planned = append(planned, plannedProfile{
			id:         pID,
			action:     action,
			bundlePath: bundlePath,
		})
	}
	return planned, nil
}

func validateProfileBundleFile(bundlePath string) (string, error) {
	data, err := readLimitedFile(bundlePath)
	if err != nil {
		return "", fmt.Errorf("read profile bundle %q: %w", bundlePath, err)
	}
	var pb core.ProfileBundle
	if err := yaml.Unmarshal(data, &pb); err != nil {
		return "", fmt.Errorf("parse profile bundle %q: %w", bundlePath, err)
	}
	if err := core.ValidateProfileID(pb.Profile.ID); err != nil {
		return "", fmt.Errorf("validate profile bundle %q: %w", bundlePath, err)
	}
	if err := pb.Profile.ValidateType(); err != nil {
		return "", fmt.Errorf("validate profile bundle %q: %w", bundlePath, err)
	}
	if err := pb.Profile.ValidateRunner(); err != nil {
		return "", fmt.Errorf("validate profile bundle %q: %w", bundlePath, err)
	}
	return pb.Profile.ID, nil
}

func openAndImportBundle(sourcePath string, isTarGz bool) (_ *coresquad.ExportBundle, retErr error) {
	f, err := os.Open(sourcePath) // #nosec G304 -- sourcePath is the operator's import argument
	if err != nil {
		return nil, fmt.Errorf("open bundle %q: %w", sourcePath, err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && retErr == nil {
			retErr = fmt.Errorf("close bundle %q: %w", sourcePath, cerr)
		}
	}()

	if isTarGz {
		b, err := coresquad.Import(f)
		if err != nil {
			return nil, fmt.Errorf("import tar.gz bundle %q: %w", sourcePath, err)
		}
		return b, nil
	}
	b, err := coresquad.ImportYAML(f)
	if err != nil {
		return nil, fmt.Errorf("import yaml bundle %q: %w", sourcePath, err)
	}
	return b, nil
}

func readLimitedFile(path string) (data []byte, retErr error) {
	f, err := os.Open(path) // #nosec G304 -- path is the operator's import argument
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && retErr == nil {
			retErr = fmt.Errorf("close %q: %w", path, cerr)
		}
	}()

	data, err = io.ReadAll(io.LimitReader(f, coresquad.MaxBundleSize+1))
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	if int64(len(data)) > coresquad.MaxBundleSize {
		return nil, fmt.Errorf("file %q exceeds maximum size of %d bytes", path, coresquad.MaxBundleSize)
	}
	return data, nil
}

func profileImportAction(profileID string, force bool) (string, error) {
	dir, err := core.GetProfileDir(profileID)
	if err != nil {
		return "", fmt.Errorf("resolve profile directory %q: %w", profileID, err)
	}
	_, err = os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return importActionCreate, nil
	}
	if err != nil {
		return "", fmt.Errorf("stat profile directory %q: %w", profileID, err)
	}
	if !force {
		return "", fmt.Errorf("%w: profile %q already exists (pass --force to overwrite)", domain.ErrConflict, profileID)
	}
	return importActionOverwrite, nil
}

func squadImportAction(squadID string, force bool) (string, error) {
	_, err := defaultManager.Get(squadID)
	if err == nil {
		if !force {
			return "", fmt.Errorf("%w: squad %q already exists (pass --force to update)", domain.ErrConflict, squadID)
		}
		return importActionUpdate, nil
	}
	if strings.Contains(err.Error(), "squad not found:") {
		return importActionCreate, nil
	}
	return "", fmt.Errorf("check existing squad %q: %w", squadID, err)
}

func applyImportPlan(ctx context.Context, plan *importPlan, force bool) (*coresquad.Squad, error) {
	for _, p := range plan.profiles {
		if p.bundlePath != "" {
			if _, _, err := core.ImportProfileBundleWithContext(ctx, p.bundlePath, "", force); err != nil {
				return nil, fmt.Errorf("import profile bundle %q: %w", p.bundlePath, err)
			}
			continue
		}
		if err := importProfileRecord(ctx, p.record, force); err != nil {
			return nil, err
		}
	}

	if plan.squadAction == importActionUpdate {
		if err := defaultManager.Update(plan.squad); err != nil {
			return nil, fmt.Errorf("update squad %q: %w", plan.squad.ID, err)
		}
	} else {
		if err := defaultManager.Create(plan.squad); err != nil {
			return nil, fmt.Errorf("create squad %q: %w", plan.squad.ID, err)
		}
	}

	for _, member := range plan.squad.Members {
		syncProfileSquad(member, plan.squad.ID, true)
	}

	saved, err := defaultManager.Get(plan.squad.ID)
	if err != nil {
		return nil, fmt.Errorf("read back squad %q: %w", plan.squad.ID, err)
	}
	return saved, nil
}

func importProfileRecord(ctx context.Context, p *core.Profile, force bool) error {
	if p == nil {
		return fmt.Errorf("profile record is nil")
	}
	if err := core.ValidateProfileID(p.ID); err != nil {
		return fmt.Errorf("validate profile %q: %w", p.ID, err)
	}
	if err := p.ValidateType(); err != nil {
		return fmt.Errorf("validate profile %q: %w", p.ID, err)
	}
	if err := p.ValidateRunner(); err != nil {
		return fmt.Errorf("validate profile %q: %w", p.ID, err)
	}

	profileDir, err := core.GetProfileDir(p.ID)
	if err != nil {
		return fmt.Errorf("resolve profile directory %q: %w", p.ID, err)
	}
	_, err = os.Stat(profileDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat profile directory %q: %w", p.ID, err)
	}
	if err == nil {
		if !force {
			return fmt.Errorf("%w: profile %q already exists", domain.ErrConflict, p.ID)
		}
		if err := os.RemoveAll(profileDir); err != nil {
			return fmt.Errorf("remove existing profile %q: %w", p.ID, err)
		}
	}

	if err := core.CreateProfileWithContext(ctx, p.ID, *p); err != nil {
		return fmt.Errorf("create profile %q: %w", p.ID, err)
	}
	return nil
}

func renderImportResult(w io.Writer, format string, plan *importPlan, squad *coresquad.Squad, dryRun bool) error {
	profileActions := make([]importProfileAction, 0, len(plan.profiles))
	for _, p := range plan.profiles {
		profileActions = append(profileActions, importProfileAction{
			ID:     p.id,
			Action: p.action,
		})
	}

	if structured(format) {
		rec := newSquadRecord(squad)
		if !dryRun {
			if resolved, err := defaultManager.Resolve(squad.ID); err == nil {
				rec = newResolvedSquadRecord(defaultManager, resolved)
			}
		}
		return renderStructured(w, format, importResult{
			Source:      plan.source,
			DryRun:      dryRun,
			SquadID:     plan.squad.ID,
			SquadAction: plan.squadAction,
			Squad:       &rec,
			Profiles:    profileActions,
		})
	}

	if dryRun {
		renderImportDryRunText(w, plan, profileActions)
		return nil
	}

	renderImportAppliedText(w, plan, squad, profileActions)
	return nil
}

func renderImportDryRunText(w io.Writer, plan *importPlan, profileActions []importProfileAction) {
	_, _ = fmt.Fprintf(w, "Dry run: would %s squad %q (%s) from %s\n", plan.squadAction, plan.squad.Name, plan.squad.ID, plan.source)
	if len(profileActions) == 0 {
		_, _ = fmt.Fprintln(w, "  Profiles: (none)")
	} else {
		_, _ = fmt.Fprintln(w, "  Profiles:")
		for _, pa := range profileActions {
			_, _ = fmt.Fprintf(w, "    - %s profile %q\n", pa.Action, pa.ID)
		}
	}
	_, _ = fmt.Fprintf(w, "  Squad:    %s %q (type=%s, domain=%s, members=%d)\n",
		plan.squadAction, plan.squad.ID, plan.squad.Type, plan.squad.Domain, len(plan.squad.Members))
}

func renderImportAppliedText(w io.Writer, plan *importPlan, squad *coresquad.Squad, profileActions []importProfileAction) {
	_, _ = fmt.Fprintf(w, "Imported squad %q (%s) from %s\n", squad.Name, squad.ID, plan.source)
	_, _ = fmt.Fprintf(w, "  Action:   %s\n", plan.squadAction)
	if len(profileActions) == 0 {
		_, _ = fmt.Fprintln(w, "  Profiles: (none)")
		return
	}
	names := make([]string, 0, len(profileActions))
	for _, pa := range profileActions {
		names = append(names, fmt.Sprintf("%s (%s)", pa.ID, pa.Action))
	}
	_, _ = fmt.Fprintf(w, "  Profiles: %s\n", strings.Join(names, ", "))
}
