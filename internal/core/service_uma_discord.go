package core

import (
	"strconv"
	"strings"
)

// UmaAdapterDiscord is the uma adapter that hosts a Discord bot application.
const UmaAdapterDiscord = "discord.chat"

// Env bindings of a discord.chat service. The bot token and the public key
// keep the names Discord's Developer Portal and the aps documentation use.
const (
	EnvDiscordBotToken  = "DISCORD_BOT_TOKEN" //nolint:gosec // binding name, not a credential
	EnvDiscordPublicKey = "DISCORD_PUBLIC_KEY"
)

// Options of a discord.chat service.
const (
	// OptionDiscordApplicationID is the application, a snowflake: the
	// destination of everything the bot receives.
	OptionDiscordApplicationID = "application_id"
	// OptionDiscordBotUserID is the bot user, a snowflake: what the bot
	// authored is never run, and a mention of it is what addresses the bot.
	OptionDiscordBotUserID = "bot_user_id"
)

// The receive modes of a discord.chat service. The Gateway carries messages
// and interactions to a receiver `aps serve` runs; the Interactions Endpoint
// is the service webhook and carries interactions only.
const (
	UmaReceiveGateway      = "gateway"
	UmaReceiveInteractions = "interactions"
)

var umaDiscordSpec = UmaAdapterSpec{
	Key:         UmaAdapterDiscord,
	Platform:    probeAdapterDiscord,
	RequiredEnv: []string{EnvDiscordBotToken, EnvDiscordPublicKey},
	// The Gateway is the default: it is the only way plain messages arrive,
	// and it needs the bot token alone. The public key verifies requests to
	// the Interactions Endpoint, which the Gateway has none of.
	defaultReceive: UmaReceiveGateway,
	receiveModes: []UmaReceiveMode{
		{Name: UmaReceiveGateway, Receiver: true, OmitEnv: []string{EnvDiscordPublicKey}},
		{Name: UmaReceiveInteractions},
	},
	validate: validateUmaDiscord,
}

// validateUmaDiscord checks what the uma discord.chat adapter cannot run
// without: the application and the bot user, as snowflakes.
func validateUmaDiscord(service *ServiceConfig, result *ServiceValidationResult) {
	for _, option := range []struct{ name, what string }{
		{OptionDiscordApplicationID, "the application ID, a snowflake such as 1234567890123456789"},
		{OptionDiscordBotUserID, "the bot user ID, a snowflake such as 1234567890123456789"},
	} {
		value := strings.TrimSpace(service.Options[option.name])
		switch {
		case value == "":
			result.Issues = append(result.Issues, "uma "+UmaAdapterDiscord+" requires option "+option.name+" ("+option.what+")")
		case !isDiscordSnowflake(value):
			result.Issues = append(result.Issues, "uma "+UmaAdapterDiscord+" option "+option.name+" must be a Discord snowflake ("+option.what+")")
		}
	}
}

// isDiscordSnowflake reports whether s is a snowflake: decimal digits of a
// non-zero 64-bit unsigned integer.
func isDiscordSnowflake(s string) bool {
	if s == "" || len(s) > 20 || s[0] == '0' {
		return false
	}
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}
