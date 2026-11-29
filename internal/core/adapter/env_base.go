package adapter

import (
	"os"

	"hop.top/aps/internal/core/envhygiene"
)

// adapterBaseEnv returns the caller env an adapter child may see: the
// default allowlist plus the adapter config's env_passthrough list;
// env_inherit: all restores the full caller env.
func adapterBaseEnv(device *Adapter) []string {
	var cfg envhygiene.Config
	if device != nil {
		if s, ok := device.Config["env_inherit"].(string); ok {
			cfg.Inherit = s
		}
		switch v := device.Config["env_passthrough"].(type) {
		case []string:
			cfg.Passthrough = v
		case []any:
			for _, e := range v {
				if s, ok := e.(string); ok {
					cfg.Passthrough = append(cfg.Passthrough, s)
				}
			}
		}
	}
	return envhygiene.Base(os.Environ(), cfg)
}
