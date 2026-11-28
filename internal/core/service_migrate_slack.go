package core

import "strings"

// Names of the aps-native Slack options that moved to bindings or went away.
const (
	optionSlackSigningSecret    = "signing_secret"
	optionSlackSigningSecretEnv = "signing_secret_env"
)

func init() {
	RegisterServiceMigration(ServiceTypeMessage, "slack", migrateNativeSlack)
}

// migrateNativeSlack moves a service of the retired aps-native Slack provider
// to slack.chat.
//
// The bot token binding, bot_user_id, require_bot_mention, app_id and every
// aps-level option stay as they are. The signing secret, which the native
// provider read from options, a binding or the environment, moves to the
// SLACK_SIGNING_SECRET binding in the order the native provider preferred:
// a literal in signing_secret, a literal binding, the variable named by
// signing_secret_env (bound by reference), a bound reference. Options only
// the native provider read (the dedup retention, the API base URL, an
// explicit provider, a receive mode other than webhook, the Slack signature
// scheme, which uma applies on its own) are dropped.
//
// Missing: the workspace (team_id), which the native provider never needed
// and which cannot be read without calling Slack; bot_user_id when it was
// not set, since uma needs it; a bot token or signing secret never bound; and
// any Slack ID that is not shaped like one.
func migrateNativeSlack(svc *ServiceConfig) (*ServiceConfig, []string) {
	moveServiceToUma(svc, umaKeySlack)
	var missing []string

	if !serviceBound(svc, EnvSlackBotToken) {
		missing = append(missing, EnvSlackBotToken)
	}

	literal := takeServiceOption(svc, optionSlackSigningSecret)
	envName := takeServiceOption(svc, optionSlackSigningSecretEnv)
	_, boundRef := SplitSecretRef(svc.Env[EnvSlackSigningSecret])
	boundLiteral := serviceBound(svc, EnvSlackSigningSecret) && !boundRef
	switch {
	case literal != "":
		bindServiceEnv(svc, EnvSlackSigningSecret, literal)
	case boundLiteral:
	case envName != "":
		bindServiceEnv(svc, EnvSlackSigningSecret, SecretRefPrefix+envName)
	case boundRef:
	default:
		missing = append(missing, EnvSlackSigningSecret)
	}

	for _, native := range []string{"dedup_ttl", "slack_api_base_url", "provider"} {
		delete(svc.Options, native)
	}
	if mode := strings.TrimSpace(svc.Options[optionReceive]); mode != "" && !strings.EqualFold(mode, receiveModeWebhook) {
		delete(svc.Options, optionReceive)
	}
	if strings.EqualFold(strings.TrimSpace(svc.Options[OptionAuthScheme]), AuthSchemeSlack) {
		delete(svc.Options, OptionAuthScheme)
	}

	for _, id := range []struct {
		option, what string
		required     bool
	}{
		{OptionSlackTeamID, "the workspace ID, such as T0123", true},
		{OptionSlackBotUserID, "the app's bot user ID, such as U0123", true},
		{OptionSlackAppID, "the app ID, such as A0123", false},
	} {
		value := strings.TrimSpace(svc.Options[id.option])
		switch {
		case value == "" && id.required:
			missing = append(missing, id.option)
		case value != "" && !slackIDPattern.MatchString(value):
			missing = append(missing, id.option+" ("+id.what+")")
		}
	}
	return svc, missing
}
