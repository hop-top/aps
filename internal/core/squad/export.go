package squad

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"time"

	"gopkg.in/yaml.v3"
	"hop.top/aps/internal/core"
)

const (
	// MaxBundleSize bounds the uncompressed size of an imported squad bundle (16 MiB).
	MaxBundleSize int64 = 16 << 20

	bundleFileName = "squad-bundle.yaml"
)

// ExportBundle represents a squad export with its member profiles.
type ExportBundle struct {
	Squad      Squad           `json:"squad" yaml:"squad"`
	Profiles   []*core.Profile `json:"profiles" yaml:"profiles"`
	ExportedAt time.Time       `json:"exported_at" yaml:"exported_at"`
}

// ValidateSquadID reports whether id is safe to use as a squad storage
// directory name on every supported platform.
func ValidateSquadID(id string) error {
	return validStorageID(id)
}

// ValidateExportBundle checks that bundle has a valid storage squad ID,
// required squad metadata, and valid profile IDs and configs for every
// embedded profile. Call this before any write or --force deletion.
func ValidateExportBundle(bundle *ExportBundle) error {
	if bundle == nil {
		return fmt.Errorf("export bundle is nil")
	}
	if err := validStorageID(bundle.Squad.ID); err != nil {
		return err
	}
	if bundle.Squad.Name == "" {
		return fmt.Errorf("squad name is required")
	}
	if err := bundle.Squad.Type.Validate(); err != nil {
		return err
	}
	if err := bundle.Squad.ValidateComposition(); err != nil {
		return err
	}

	seen := make(map[string]struct{}, len(bundle.Profiles))
	for i, p := range bundle.Profiles {
		if p == nil {
			return fmt.Errorf("bundle profile at index %d is nil", i)
		}
		if err := core.ValidateProfileID(p.ID); err != nil {
			return fmt.Errorf("invalid profile in bundle: %w", err)
		}
		if _, dup := seen[p.ID]; dup {
			return fmt.Errorf("duplicate profile ID in bundle: %q", p.ID)
		}
		seen[p.ID] = struct{}{}
		if err := p.ValidateType(); err != nil {
			return fmt.Errorf("bundle profile %q: %w", p.ID, err)
		}
		if err := p.ValidateRunner(); err != nil {
			return fmt.Errorf("bundle profile %q: %w", p.ID, err)
		}
	}
	return nil
}

// BuildExportBundle loads a squad and all of its member profiles into a
// portable ExportBundle. Secret values live in per-profile secrets.env files
// and are never included in exported bundles.
func BuildExportBundle(mgr *Manager, squadID string) (*ExportBundle, error) {
	resolved, err := mgr.Resolve(squadID)
	if err != nil {
		return nil, err
	}

	bundle := &ExportBundle{
		Squad:      resolved.Squad,
		Profiles:   make([]*core.Profile, 0, len(resolved.EffectiveMembers)),
		ExportedAt: time.Now().UTC(),
	}

	for _, profileID := range resolved.EffectiveMembers {
		profile, err := core.LoadProfile(profileID)
		if err != nil {
			return nil, fmt.Errorf("load member profile %s: %w", profileID, err)
		}
		bundle.Profiles = append(bundle.Profiles, profile)
	}

	return bundle, nil
}

// ExportYAML serializes a squad and its member profiles as a single YAML
// bundle document.
func ExportYAML(mgr *Manager, squadID string) ([]byte, error) {
	bundle, err := BuildExportBundle(mgr, squadID)
	if err != nil {
		return nil, err
	}

	data, err := yaml.Marshal(bundle)
	if err != nil {
		return nil, fmt.Errorf("marshal bundle: %w", err)
	}
	return data, nil
}

// Export creates a gzip tarball containing the squad definition and all
// member profiles serialized as a single YAML bundle.
func Export(mgr *Manager, squadID string) ([]byte, error) {
	squadData, err := ExportYAML(mgr, squadID)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	hdr := &tar.Header{
		Name:    bundleFileName,
		Size:    int64(len(squadData)),
		Mode:    0o644,
		ModTime: time.Now().UTC(),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return nil, fmt.Errorf("write tar header: %w", err)
	}
	if _, err := tw.Write(squadData); err != nil {
		return nil, fmt.Errorf("write tar payload: %w", err)
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("close tar writer: %w", err)
	}
	if err := gw.Close(); err != nil {
		return nil, fmt.Errorf("close gzip writer: %w", err)
	}

	return buf.Bytes(), nil
}

// ImportYAML reads a YAML squad bundle produced by ExportYAML, enforces the
// maximum bundle size cap, and validates its squad and profile identifiers.
func ImportYAML(r io.Reader) (*ExportBundle, error) {
	data, err := readLimitedBundle(r)
	if err != nil {
		return nil, err
	}
	return parseAndValidateBundle(data)
}

// Import reads a gzip tarball produced by Export, enforces the maximum bundle
// size cap, and validates its squad and profile identifiers.
func Import(r io.Reader) (_ *ExportBundle, retErr error) {
	gr, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("decompress: %w", err)
	}
	defer func() {
		if cerr := gr.Close(); cerr != nil && retErr == nil {
			retErr = fmt.Errorf("close gzip reader: %w", cerr)
		}
	}()

	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar entry: %w", err)
		}

		if path.Clean(hdr.Name) == bundleFileName {
			if hdr.Size > MaxBundleSize {
				return nil, fmt.Errorf("bundle %s exceeds maximum size of %d bytes", bundleFileName, MaxBundleSize)
			}
			data, err := readLimitedBundle(tr)
			if err != nil {
				return nil, err
			}
			return parseAndValidateBundle(data)
		}
	}

	return nil, fmt.Errorf("%s not found in archive", bundleFileName)
}

func readLimitedBundle(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxBundleSize+1))
	if err != nil {
		return nil, fmt.Errorf("read bundle: %w", err)
	}
	if int64(len(data)) > MaxBundleSize {
		return nil, fmt.Errorf("bundle exceeds maximum size of %d bytes", MaxBundleSize)
	}
	return data, nil
}

func parseAndValidateBundle(data []byte) (*ExportBundle, error) {
	var bundle ExportBundle
	if err := yaml.Unmarshal(data, &bundle); err != nil {
		return nil, fmt.Errorf("parse bundle: %w", err)
	}
	if err := ValidateExportBundle(&bundle); err != nil {
		return nil, err
	}
	return &bundle, nil
}
