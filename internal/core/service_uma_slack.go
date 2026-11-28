package core

import (
	"regexp"
	"strings"
)

// umaKeySlack is the uma adapter key of Slack workspace chat.
const umaKeySlack = "slack.chat"

// Env binding names and options read by the uma Slack adapter. The bindings
// match the names the retired Slack provider read, so an operator moving a
// service keeps them.
const (
	EnvSlackBotToken      = "SLACK_BOT_TOKEN"      //nolint:gosec // binding name, not a credential
	EnvSlackSigningSecret = "SLACK_SIGNING_SECRET" //nolint:gosec // binding name, not a credential

	// OptionSlackTeamID is the workspace the service serves (T0123). uma binds
	// a channel to one workspace install and drops events of any other.
	OptionSlackTeamID = "team_id"
	// OptionSlackBotUserID is the app's bot user (U0123): its own messages are
	// never reported back, and a mention of it is what "mentioned" means.
	OptionSlackBotUserID = "bot_user_id"
	// OptionSlackAppID optionally restricts events to one app (A0123).
	OptionSlackAppID = "app_id"
	// OptionSlackRequireMention reports a channel message only when it
	// mentions the bot; direct messages always pass.
	OptionSlackRequireMention = "require_bot_mention"
)

// slackIDPattern is the shape of Slack IDs (T0123, U0123, A0123).
var slackIDPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,31}$`)

var umaSlackSpec = UmaAdapterSpec{
	Key:         umaKeySlack,
	Platform:    probeAdapterSlack,
	RequiredEnv: []string{EnvSlackBotToken, EnvSlackSigningSecret},
	validate:    validateUmaSlack,
}

// validateUmaSlack checks what the uma slack.chat adapter cannot run without:
// the workspace and the bot user, in Slack's ID shape.
func validateUmaSlack(service *ServiceConfig, result *ServiceValidationResult) {
	options := service.Options
	check := func(option, what string, required bool) {
		value := strings.TrimSpace(options[option])
		switch {
		case value == "" && required:
			result.Issues = append(result.Issues, "uma "+umaKeySlack+" requires option "+option+" ("+what+")")
		case value != "" && !slackIDPattern.MatchString(value):
			result.Issues = append(result.Issues, "uma "+umaKeySlack+" option "+option+" must be a Slack ID ("+what+")")
		}
	}
	check(OptionSlackTeamID, "the workspace ID, such as T0123", true)
	check(OptionSlackBotUserID, "the app's bot user ID, such as U0123", true)
	check(OptionSlackAppID, "the app ID, such as A0123", false)
	if mode := strings.TrimSpace(options["receive"]); mode != "" && !strings.EqualFold(mode, receiveModeWebhook) {
		result.Issues = append(result.Issues, "uma "+umaKeySlack+" receives Events API requests at the service webhook; "+
			"receive mode must be webhook (Socket Mode is not hosted)")
	}
}
