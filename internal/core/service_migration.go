package core

import (
	"sort"
	"strings"
)

// ServiceMigration rewrites a service configured for a retired aps-native
// adapter into its uma-hosted form. It must not touch the filesystem or the
// network and must not mutate its argument. It returns the rewritten service
// and the names of the options or env bindings the operator still has to
// supply before the rewritten service validates (names only, never values).
type ServiceMigration func(svc *ServiceConfig) (migrated *ServiceConfig, missing []string)

// serviceMigrations holds the migrations by retired (type, adapter).
var serviceMigrations = map[string]ServiceMigration{}

func serviceMigrationKey(serviceType, adapter string) string {
	return strings.ToLower(strings.TrimSpace(serviceType)) + "/" + strings.ToLower(strings.TrimSpace(adapter))
}

// RegisterServiceMigration registers the migration of services whose type and
// adapter were retired. It is called from init functions; registering the
// same pair twice is a programming error and panics.
func RegisterServiceMigration(serviceType, adapter string, m ServiceMigration) {
	key := serviceMigrationKey(serviceType, adapter)
	if _, dup := serviceMigrations[key]; dup {
		panic("core: service migration registered twice for " + key)
	}
	serviceMigrations[key] = m
}

// ServiceMigrationFor returns the migration for a service whose adapter was
// retired; ok is false for any other service.
func ServiceMigrationFor(svc *ServiceConfig) (m ServiceMigration, ok bool) {
	if svc == nil {
		return nil, false
	}
	m, ok = serviceMigrations[serviceMigrationKey(svc.Type, svc.Adapter)]
	return m, ok
}

// RetiredServiceAdapters lists the retired "type/adapter" pairs, sorted.
func RetiredServiceAdapters() []string {
	out := make([]string, 0, len(serviceMigrations))
	for key := range serviceMigrations {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}
