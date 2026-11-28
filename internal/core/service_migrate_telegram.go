package core

import (
	"strings"
)

// telegramWebhookSecretMin is the shortest webhook secret token uma accepts.
const telegramWebhookSecretMin = 16

// telegramWebhookSecretMax is the longest secret token Telegram allows.
const telegramWebhookSecretMax = 256

// Names of the aps-native Telegram options that moved to bindings.
const (
	optionTelegramSecretToken    = "webhook_secret_token"
	optionTelegramSecretTokenEnv = "webhook_secret_token_env"
)

func init() {
	RegisterServiceMigration(ServiceTypeMessage, "telegram", migrateNativeTelegram)
}

// migrateNativeTelegram moves a service of the retired aps-native Telegram
// provider to telegram.messages.
//
// The bot token binding and every aps-level option (allowlists, routing,
// reply, history) stay as they are. The webhook secret, which the native
// provider read from options, moves to the TELEGRAM_WEBHOOK_SECRET_TOKEN
// binding: a literal of at least 16 bytes is carried, one environment
// variable named by webhook_secret_token_env is bound by reference. The native
// provider never polled, so a receive mode "polling" is kept as the operator
// wrote it and, with it, the secret is not required.
//
// Missing: the secret (a literal too short for uma counts as absent), the
// bot's username, which the native provider never needed, and the bot token
// when it was never bound.
func migrateNativeTelegram(svc *ServiceConfig) (*ServiceConfig, []string) {
	moveServiceToUma(svc, UmaAdapterTelegram)
	var missing []string

	if !serviceBound(svc, EnvTelegramBotToken) {
		missing = append(missing, EnvTelegramBotToken)
	}

	literal := takeServiceOption(svc, optionTelegramSecretToken)
	envName := takeServiceOption(svc, optionTelegramSecretTokenEnv)
	polling := strings.EqualFold(strings.TrimSpace(svc.Options[optionReceive]), UmaReceivePolling)
	secretMissing := EnvTelegramWebhookSecret + " (at least 16 bytes)"
	switch {
	case literal != "":
		// The native provider checked the literal first and the variable only
		// without one, so a literal that does not qualify is not replaced by
		// the variable.
		if len(literal) >= telegramWebhookSecretMin && len(literal) <= telegramWebhookSecretMax && !strings.ContainsAny(literal, "\r\n") {
			bindServiceEnv(svc, EnvTelegramWebhookSecret, literal)
		} else if !polling {
			missing = append(missing, secretMissing)
		}
	case envName != "":
		// What the variable holds is not known here; uma refuses a short one
		// when the service starts.
		bindServiceEnv(svc, EnvTelegramWebhookSecret, SecretRefPrefix+envName)
	case !serviceBound(svc, EnvTelegramWebhookSecret) && !polling:
		missing = append(missing, secretMissing)
	}

	if !telegramUsername.MatchString(strings.TrimSpace(svc.Options[OptionBotUsername])) {
		missing = append(missing, OptionBotUsername)
	}
	return svc, missing
}
