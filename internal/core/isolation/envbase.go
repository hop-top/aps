package isolation

import (
	"fmt"
	"os"

	"hop.top/aps/internal/core"
	"hop.top/aps/internal/core/envhygiene"
)

// baseEnv returns the allowlisted caller env for the profile at
// profileYaml; env.inherit: all restores the full caller env.
func baseEnv(profileID, profileYaml string) ([]string, error) {
	profile, err := core.LoadProfileFromPath(profileID, profileYaml)
	if err != nil {
		return nil, fmt.Errorf("failed to load profile: %w", err)
	}
	return envhygiene.Base(os.Environ(), profile.Env), nil
}
