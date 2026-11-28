package core

import (
	"fmt"
	"strings"
)

// MigrateServicesCommand is the command that rewrites services of retired
// adapters into their uma-hosted form.
const MigrateServicesCommand = "aps migrate services"

// RetiredServiceHint is what an operator does about a retired adapter. It names
// the command and its preview, and carries no service configuration.
const RetiredServiceHint = `run "` + MigrateServicesCommand + `" to move it to its uma-hosted adapter ` +
	`(preview with "` + MigrateServicesCommand + ` --dry-run")`

// RetiredServiceIssue returns the validation issue of a service whose type and
// adapter were retired; ok is false for any other service.
func RetiredServiceIssue(svc *ServiceConfig) (issue string, ok bool) {
	if _, retired := ServiceMigrationFor(svc); !retired {
		return "", false
	}
	return fmt.Sprintf("adapter %s was retired: %s", retiredPair(svc), RetiredServiceHint), true
}

// RetiredServiceNotice is the short notice served in place of a retired
// service's webhook. It names the command and nothing of the configuration.
func RetiredServiceNotice() string {
	return `this service's adapter was retired; its operator must run "` + MigrateServicesCommand + `"`
}

// RetiredServiceAddRefusal is the error of adding a service whose adapter was
// retired.
func RetiredServiceAddRefusal(svc *ServiceConfig) (msg string, ok bool) {
	if _, retired := ServiceMigrationFor(svc); !retired {
		return "", false
	}
	return fmt.Sprintf("adapter %s was retired and cannot be added: add a uma service instead "+
		"(--type uma with --uma-adapter, one of %s); to move an existing service, %s",
		retiredPair(svc), strings.Join(UmaAdapterCatalogue(), ", "), RetiredServiceHint), true
}

func retiredPair(svc *ServiceConfig) string {
	return strings.ToLower(strings.TrimSpace(svc.Type)) + "/" + strings.ToLower(strings.TrimSpace(svc.Adapter))
}

// ServiceMigrationPlan is the outcome of migrating one service of a retired
// adapter: the service as it would be saved, and what the operator still has
// to supply. It holds no value of the service's secrets beyond the service
// itself; Missing carries names only.
type ServiceMigrationPlan struct {
	// ID is the service id.
	ID string
	// From is the retired "type/adapter" pair.
	From string
	// UmaAdapter is the uma adapter key the service moves to.
	UmaAdapter string
	// Service is the migrated service.
	Service *ServiceConfig
	// Missing names the options and env bindings the uma adapter requires and
	// the old configuration could not supply.
	Missing []string
}

// PlanServiceMigration runs the registered migration of a service whose
// adapter was retired; ok is false for any other service. The service passed
// in is not changed.
func PlanServiceMigration(svc *ServiceConfig) (plan ServiceMigrationPlan, ok bool) {
	migrate, retired := ServiceMigrationFor(svc)
	if !retired {
		return ServiceMigrationPlan{}, false
	}
	migrated, missing := migrate(cloneServiceConfig(svc))
	if migrated == nil {
		migrated = cloneServiceConfig(svc)
	}
	return ServiceMigrationPlan{
		ID:         svc.ID,
		From:       retiredPair(svc),
		UmaAdapter: strings.TrimSpace(migrated.Options[OptionUmaAdapter]),
		Service:    migrated,
		Missing:    missing,
	}, true
}

// cloneServiceConfig copies a service so a migration may edit the copy's
// options, bindings and labels. Routing and runtime records are shared: a
// migration leaves them as they are.
func cloneServiceConfig(svc *ServiceConfig) *ServiceConfig {
	out := *svc
	out.Env = cloneStringMap(svc.Env)
	out.Labels = cloneStringMap(svc.Labels)
	out.Options = cloneStringMap(svc.Options)
	return &out
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// moveServiceToUma rewrites svc, a copy a migration owns, to run on the uma
// adapter key.
func moveServiceToUma(svc *ServiceConfig, key string) {
	svc.Adapter = AdapterUma
	if svc.Options == nil {
		svc.Options = map[string]string{}
	}
	svc.Options[OptionUmaAdapter] = key
}

// takeServiceOption removes an option from svc and returns its trimmed value.
func takeServiceOption(svc *ServiceConfig, key string) string {
	value := strings.TrimSpace(svc.Options[key])
	delete(svc.Options, key)
	return value
}

// serviceBound reports whether svc binds the env name to a non-blank value.
func serviceBound(svc *ServiceConfig, name string) bool {
	return strings.TrimSpace(svc.Env[name]) != ""
}

// bindServiceEnv binds the env name on svc, which a migration owns.
func bindServiceEnv(svc *ServiceConfig, name, value string) {
	if svc.Env == nil {
		svc.Env = map[string]string{}
	}
	svc.Env[name] = value
}
