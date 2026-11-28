package core

import "strings"

// Names of the aps-native Teams options that moved to bindings or went away.
const (
	optionTeamsAppID    = "app_id"
	optionTeamsAppIDEnv = "app_id_env"
)

func init() {
	RegisterServiceMigration(ServiceTypeMessage, "teams", migrateNativeTeams)
}

// migrateNativeTeams moves a service of the retired aps-native Teams provider
// to microsoft.teams.
//
// TEAMS_APP_PASSWORD, an app id already bound to TEAMS_APP_ID, tenant_id and
// every aps-level option stay as they are. An app id the native provider read
// from the app_id option (a literal or a secret reference) or from the
// variable named by app_id_env moves to the TEAMS_APP_ID binding, the latter
// by reference. Options only the native provider read (the token endpoint, a
// receive mode other than webhook) are dropped.
//
// Missing: service_url, which is never defaulted because sovereign clouds
// differ and the native provider took it from each activity; tenant_id when
// absent or not a GUID, since uma mints the Bot Connector token for that
// tenant; an app id or client secret never bound. A bot registered as
// multi-tenant has no microsoft.teams equivalent.
func migrateNativeTeams(svc *ServiceConfig) (*ServiceConfig, []string) {
	moveServiceToUma(svc, UmaAdapterTeams)
	var missing []string

	appID := takeServiceOption(svc, optionTeamsAppID)
	appIDEnv := takeServiceOption(svc, optionTeamsAppIDEnv)
	switch {
	case serviceBound(svc, EnvTeamsAppID):
	case appID != "":
		bindServiceEnv(svc, EnvTeamsAppID, appID)
	case appIDEnv != "":
		bindServiceEnv(svc, EnvTeamsAppID, SecretRefPrefix+appIDEnv)
	default:
		missing = append(missing, EnvTeamsAppID)
	}
	certificate := serviceBound(svc, EnvTeamsCertificate) && serviceBound(svc, EnvTeamsPrivateKey)
	if !serviceBound(svc, EnvTeamsAppPassword) && !certificate {
		missing = append(missing, EnvTeamsAppPassword)
	}

	delete(svc.Options, "teams_token_url")
	if mode := strings.TrimSpace(svc.Options[optionReceive]); mode != "" && !strings.EqualFold(mode, receiveModeWebhook) {
		delete(svc.Options, optionReceive)
	}

	if !teamsGUID.MatchString(strings.TrimSpace(svc.Options[OptionTeamsTenantID])) {
		if strings.TrimSpace(svc.Options[OptionTeamsTenantID]) == "" {
			missing = append(missing, OptionTeamsTenantID)
		} else {
			missing = append(missing, OptionTeamsTenantID+" (the Microsoft Entra tenant ID, a GUID)")
		}
	}
	if !validTeamsServiceURL(svc.Options[OptionTeamsServiceURL]) {
		missing = append(missing, OptionTeamsServiceURL)
	}
	return svc, missing
}
