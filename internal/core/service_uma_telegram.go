package core

import (
	"regexp"
	"strconv"
	"strings"
)

// UmaAdapterTelegram is the uma adapter that hosts a Telegram bot.
const UmaAdapterTelegram = "telegram.messages"

// Env bindings of a telegram.messages service. The bot token keeps the name
// the aps-native Telegram provider reads. uma refuses every webhook request
// without a secret token, so that secret is a binding too.
const (
	EnvTelegramBotToken      = "TELEGRAM_BOT_TOKEN" //nolint:gosec // binding name, not a credential
	EnvTelegramWebhookSecret = "TELEGRAM_WEBHOOK_SECRET_TOKEN"
)

// Options of a telegram.messages service.
const (
	// OptionBotUsername is the bot's username without "@"; uma needs it to
	// tell a mention of the bot from any other.
	OptionBotUsername = "bot_username"
	// OptionBotID is the bot's user ID, the number before the colon of its
	// token; it is read from the token when unset.
	OptionBotID = "bot_id"
	// OptionMentionsOnly reports a group message only when it addresses the
	// bot.
	OptionMentionsOnly = "mentions_only"
)

// telegramUsername is a bot username as Telegram issues it: 5 to 32 letters,
// digits or underscores, ending in "bot".
var telegramUsername = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{1,28}[Bb][Oo][Tt]$`)

var umaTelegramSpec = UmaAdapterSpec{
	Key:         UmaAdapterTelegram,
	Platform:    probeAdapterTelegram,
	RequiredEnv: []string{EnvTelegramBotToken, EnvTelegramWebhookSecret},
	// Long polling reads the bot's updates with the bot token alone: there is
	// no webhook request to authenticate.
	receiveModes: []UmaReceiveMode{
		{Name: receiveModeWebhook},
		{Name: UmaReceivePolling, Receiver: true, OmitEnv: []string{EnvTelegramWebhookSecret}},
	},
	validate: validateUmaTelegram,
}

func validateUmaTelegram(svc *ServiceConfig, r *ServiceValidationResult) {
	options := svc.Options
	if name := strings.TrimSpace(options[OptionBotUsername]); !telegramUsername.MatchString(name) {
		r.Issues = append(r.Issues, "uma telegram.messages requires option "+OptionBotUsername+
			": the bot's username without @, 5 to 32 letters, digits or _, ending in bot")
	}
	if id := strings.TrimSpace(options[OptionBotID]); id != "" {
		if n, err := strconv.ParseInt(id, 10, 64); err != nil || n <= 0 {
			r.Issues = append(r.Issues, "uma telegram.messages option "+OptionBotID+" must be the bot's numeric user ID")
		}
	}
	if v := strings.TrimSpace(options[OptionMentionsOnly]); v != "" && !strings.EqualFold(v, "true") && !strings.EqualFold(v, "false") {
		r.Issues = append(r.Issues, "uma telegram.messages option "+OptionMentionsOnly+" must be true or false")
	}
}
