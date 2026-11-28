package core

import (
	"maps"
	"strings"
)

func init() {
	RegisterServiceMigration(ServiceTypeMessage, "discord", migrateDiscordService)
}

// discordNativeOptions are the options only the retired Discord provider
// read: where it found the application's public key, and the generic webhook
// authentication of a relay that posted message JSON. The uma-hosted service
// reads the public key from a binding and accepts no relay.
var discordNativeOptions = []string{
	"discord_public_key", "discord_public_key_env", "interaction_public_key", "interaction_public_key_env",
	OptionAuthScheme, OptionAuthToken, OptionAuthTokenEnv, OptionSignatureSecret, OptionSignatureSecretEnv,
	OptionAuthHeader, OptionTimestampHeader, OptionRequireTimestamp, OptionTimestampTolerance,
	OptionReplayIDHeader, OptionRequireReplayCheck, OptionAuthPayload, OptionAuthAllowUnsigned, OptionAuthMinSecretBytes,
}

// migrateDiscordService rewrites a service of the retired native Discord
// provider into a discord.chat service. The bot token binding keeps its name.
// The application's public key moves to the DISCORD_PUBLIC_KEY binding from
// wherever the old service held it (a binding, or an option naming a
// variable or holding the key), and the receive mode becomes gateway, or
// interactions when the service was set to receive interactions. The
// application and the bot user are not in the old configuration: they are
// reported as missing, never guessed.
func migrateDiscordService(svc *ServiceConfig) (*ServiceConfig, []string) {
	out := *svc
	out.Adapter = AdapterUma
	out.Env = maps.Clone(svc.Env)
	out.Options = maps.Clone(svc.Options)
	if out.Env == nil {
		out.Env = map[string]string{}
	}
	if out.Options == nil {
		out.Options = map[string]string{}
	}
	out.Options[OptionUmaAdapter] = UmaAdapterDiscord

	interactions := discordNativeInteractionReceive(svc.Options)
	out.Options[optionReceive] = UmaReceiveGateway
	if interactions {
		out.Options[optionReceive] = UmaReceiveInteractions
	}
	if key := discordNativePublicKey(svc); key != "" {
		out.Env[EnvDiscordPublicKey] = key
	}
	for _, option := range discordNativeOptions {
		delete(out.Options, option)
	}

	var missing []string
	if strings.TrimSpace(out.Env[EnvDiscordBotToken]) == "" {
		missing = append(missing, EnvDiscordBotToken)
	}
	for _, option := range []string{OptionDiscordApplicationID, OptionDiscordBotUserID} {
		if strings.TrimSpace(out.Options[option]) == "" {
			missing = append(missing, option)
		}
	}
	if interactions && strings.TrimSpace(out.Env[EnvDiscordPublicKey]) == "" {
		missing = append(missing, EnvDiscordPublicKey)
	}
	return &out, missing
}

// discordNativeInteractionReceive reports the receive values the retired
// provider took as interaction receive.
func discordNativeInteractionReceive(options map[string]string) bool {
	switch strings.ToLower(strings.TrimSpace(options[optionReceive])) {
	case "interaction", "interactions", "discord-interaction", "discord-interactions":
		return true
	}
	return false
}

// discordNativePublicKey is the binding value that holds the application's
// public key, from the places the retired provider looked: an option holding
// the key, an option naming the variable that holds it, then the
// DISCORD_PUBLIC_KEY binding itself (a literal, or "env:NAME" for a variable).
// A variable is bound as "secret:NAME", which resolves against the profile's
// secrets and then the environment. Empty when the old service named none.
func discordNativePublicKey(svc *ServiceConfig) string {
	options := svc.Options
	for _, option := range []string{"discord_public_key", "interaction_public_key"} {
		if v := strings.TrimSpace(options[option]); v != "" {
			return v
		}
	}
	for _, option := range []string{"discord_public_key_env", "interaction_public_key_env"} {
		if name := strings.TrimSpace(options[option]); name != "" {
			return SecretRefPrefix + name
		}
	}
	bound := strings.TrimSpace(svc.Env[EnvDiscordPublicKey])
	if name, ok := strings.CutPrefix(bound, "env:"); ok {
		if name = strings.TrimSpace(name); name != "" {
			return SecretRefPrefix + name
		}
		return ""
	}
	return bound
}
