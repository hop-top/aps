package core

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// migrationEnvName is the shape of an env binding name in a missing list.
var migrationEnvName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// supplyMissing sets what a migration reported missing: an env binding is bound
// to a reference, an option takes the value of values (a valid one).
func supplyMissing(t *testing.T, svc *ServiceConfig, missing []string, values map[string]string) {
	t.Helper()
	for _, name := range missing {
		key, _, _ := strings.Cut(name, " ")
		if migrationEnvName.MatchString(key) {
			bindServiceEnv(svc, key, SecretRefPrefix+key)
			continue
		}
		value, ok := values[key]
		require.True(t, ok, "no test value for missing option %q", key)
		svc.Options[key] = value
	}
}

// requireMigration runs the registered migration of svc and returns the plan.
func requireMigration(t *testing.T, svc *ServiceConfig) ServiceMigrationPlan {
	t.Helper()
	plan, ok := PlanServiceMigration(svc)
	require.True(t, ok, "no migration registered for %s/%s", svc.Type, svc.Adapter)
	require.Equal(t, AdapterUma, plan.Service.Adapter)
	return plan
}

// requireNoSecretIn fails when a secret appears in any missing name.
func requireNoSecretIn(t *testing.T, missing []string, secrets ...string) {
	t.Helper()
	for _, name := range missing {
		for _, secret := range secrets {
			if secret != "" {
				assert.NotContains(t, name, secret, "a missing name must never carry a value")
			}
		}
	}
}
