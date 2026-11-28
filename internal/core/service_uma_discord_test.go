package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func umaDiscordService() *ServiceConfig {
	return &ServiceConfig{
		ID: "dc-uma", Type: "message", Adapter: AdapterUma, Profile: "assistant",
		Env: map[string]string{EnvDiscordBotToken: "secret:DISCORD_BOT_TOKEN"},
		Options: map[string]string{
			OptionUmaAdapter:           UmaAdapterDiscord,
			OptionDiscordApplicationID: "1000000000000000001",
			OptionDiscordBotUserID:     "1100000000000000001",
			"default_action":           "triage",
			"receive":                  "gateway",
			"reply":                    "text",
			"allowed_guilds":           "1300000000000000003",
		},
	}
}

func umaDiscordInteractionsService() *ServiceConfig {
	svc := umaDiscordService()
	svc.Options["receive"] = "interactions"
	svc.Env[EnvDiscordPublicKey] = "secret:DISCORD_PUBLIC_KEY"
	return svc
}

func TestValidateServiceConfig_UmaDiscordValid(t *testing.T) {
	for name, svc := range map[string]*ServiceConfig{
		"gateway":      umaDiscordService(),
		"interactions": umaDiscordInteractionsService(),
	} {
		result := ValidateServiceConfig(svc)
		assert.True(t, result.Valid, "%s issues: %v", name, result.Issues)
		assert.Empty(t, result.Issues, name)
		assert.Empty(t, result.Warnings, name)
	}
	spec, ok := UmaAdapterSpecForService(umaDiscordService())
	require.True(t, ok)
	assert.Equal(t, "discord", spec.PlatformFor(nil))
	assert.False(t, spec.ReceiveOnly)
}

func TestValidateServiceConfig_UmaDiscordIssues(t *testing.T) {
	tests := []struct {
		name   string
		base   func() *ServiceConfig
		mutate func(*ServiceConfig)
		want   string
	}{
		{"bot token binding", umaDiscordService, func(s *ServiceConfig) { delete(s.Env, EnvDiscordBotToken) }, "missing env binding DISCORD_BOT_TOKEN"},
		{"public key for interactions", umaDiscordInteractionsService, func(s *ServiceConfig) { delete(s.Env, EnvDiscordPublicKey) }, "missing env binding DISCORD_PUBLIC_KEY"},
		{"application required", umaDiscordService, func(s *ServiceConfig) { delete(s.Options, OptionDiscordApplicationID) }, "requires option application_id"},
		{"bot user required", umaDiscordService, func(s *ServiceConfig) { delete(s.Options, OptionDiscordBotUserID) }, "requires option bot_user_id"},
		{"application a snowflake", umaDiscordService, func(s *ServiceConfig) { s.Options[OptionDiscordApplicationID] = "my-app" }, "application_id must be a Discord snowflake"},
		{"bot user not zero", umaDiscordService, func(s *ServiceConfig) { s.Options[OptionDiscordBotUserID] = "0" }, "bot_user_id must be a Discord snowflake"},
		{"bot user no leading zero", umaDiscordService, func(s *ServiceConfig) { s.Options[OptionDiscordBotUserID] = "0123" }, "bot_user_id must be a Discord snowflake"},
		{"bot user fits 64 bits", umaDiscordService, func(s *ServiceConfig) { s.Options[OptionDiscordBotUserID] = "99999999999999999999" }, "bot_user_id must be a Discord snowflake"},
		{"webhook is not a mode", umaDiscordService, func(s *ServiceConfig) { s.Options["receive"] = "webhook" }, "receive mode must be one of gateway, interactions"},
		{"polling is not a mode", umaDiscordService, func(s *ServiceConfig) { s.Options["receive"] = "polling" }, "receive mode must be one of gateway, interactions"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := tc.base()
			tc.mutate(svc)
			result := ValidateServiceConfig(svc)
			assert.False(t, result.Valid)
			assert.Contains(t, joinIssues(result.Issues), tc.want)
		})
	}
}

func TestUmaDiscordGatewayIsTheDefaultAndNeedsNoPublicKey(t *testing.T) {
	svc := umaDiscordService()
	delete(svc.Options, "receive")
	result := ValidateServiceConfig(svc)
	assert.True(t, result.Valid, "issues: %v", result.Issues)
	assert.Contains(t, result.Warnings, "message receive mode not set; assuming gateway")
	assert.True(t, UmaReceiverService(svc), "unset is the gateway: a receiver runs under aps serve")
	assert.Equal(t, "gateway", UmaReceiveModeOf(svc))
	assert.NotContains(t, svc.Env, EnvDiscordPublicKey)

	interactions := umaDiscordInteractionsService()
	assert.False(t, UmaReceiverService(interactions), "the endpoint is the service webhook")
	assert.Equal(t, "interactions", UmaReceiveModeOf(interactions))
	assert.Empty(t, UmaReceiveModeOf(&ServiceConfig{Type: "message", Adapter: "sms"}), "not a uma service")
}

func TestUmaDiscordDescribesItsReceiveMode(t *testing.T) {
	gateway := DescribeServiceRuntime(umaDiscordService())
	assert.Contains(t, gateway.Receives, "aps serve")
	assert.Contains(t, gateway.Receives, "refuses")
	assert.Empty(t, gateway.Routes)
	assert.Equal(t, "gateway", gateway.Metadata.ReceiveMode)

	endpoint := DescribeServiceRuntime(umaDiscordInteractionsService())
	assert.Contains(t, endpoint.Receives, "HTTP POST")
	assert.NotEmpty(t, endpoint.Routes)
	assert.Equal(t, "interactions", endpoint.Metadata.ReceiveMode)
}

func TestUmaDiscordOptionsAreNotIgnoredButSlackOnesAre(t *testing.T) {
	svc := umaDiscordService()
	svc.Options["require_bot_mention"] = "true"
	svc.Options["allowed_channels"] = "1200000000000000002"
	hitsOf := func(s *ServiceConfig) []string {
		hits := UmaIgnoredOptions(s)
		out := make([]string, 0, len(hits))
		for _, hit := range hits {
			out = append(out, hit.Option)
		}
		return out
	}
	ignored := hitsOf(svc)
	assert.Equal(t, []string{"require_bot_mention"}, ignored, "bot_user_id, receive and the allowlists are read")
	assert.Contains(t, UmaIgnoredOptions(svc)[0].Advice, "Slack")

	other := umaDiscordService()
	other.Options[OptionUmaAdapter] = "twilio.sms"
	assert.Contains(t, hitsOf(other), "bot_user_id", "another adapter still ignores it")
}
