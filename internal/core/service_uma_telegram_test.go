package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func umaTelegramService() *ServiceConfig {
	return &ServiceConfig{
		ID:      "tg-uma",
		Type:    "message",
		Adapter: AdapterUma,
		Profile: "assistant",
		Env: map[string]string{
			EnvTelegramBotToken:      "secret:TELEGRAM_BOT_TOKEN",
			EnvTelegramWebhookSecret: "secret:TELEGRAM_WEBHOOK_SECRET_TOKEN",
		},
		Options: map[string]string{
			OptionUmaAdapter:   UmaAdapterTelegram,
			OptionBotUsername:  "aps_test_bot",
			"default_action":   "triage",
			"receive":          "webhook",
			"reply":            "text",
			"allowed_chats":    "1100",
			OptionMentionsOnly: "true",
		},
	}
}

func TestValidateServiceConfig_UmaTelegramValid(t *testing.T) {
	result := ValidateServiceConfig(umaTelegramService())
	assert.True(t, result.Valid, "issues: %v", result.Issues)
	assert.Empty(t, result.Issues)
	assert.Empty(t, result.Warnings)

	spec, ok := UmaAdapterSpecForService(umaTelegramService())
	require.True(t, ok)
	assert.Equal(t, probeAdapterTelegram, spec.PlatformFor(nil))
	assert.False(t, spec.ReceiveOnly)
}

func TestValidateServiceConfig_UmaTelegramIssues(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ServiceConfig)
		want   string
	}{
		{"bot token binding", func(s *ServiceConfig) { delete(s.Env, EnvTelegramBotToken) }, "missing env binding TELEGRAM_BOT_TOKEN"},
		{"webhook secret binding", func(s *ServiceConfig) { delete(s.Env, EnvTelegramWebhookSecret) }, "missing env binding TELEGRAM_WEBHOOK_SECRET_TOKEN"},
		{"username required", func(s *ServiceConfig) { delete(s.Options, OptionBotUsername) }, OptionBotUsername},
		{"username must end in bot", func(s *ServiceConfig) { s.Options[OptionBotUsername] = "plainname" }, OptionBotUsername},
		{"username without at sign", func(s *ServiceConfig) { s.Options[OptionBotUsername] = "@aps_test_bot" }, OptionBotUsername},
		{"bot id numeric", func(s *ServiceConfig) { s.Options[OptionBotID] = "abc" }, OptionBotID},
		{"bot id positive", func(s *ServiceConfig) { s.Options[OptionBotID] = "-5" }, OptionBotID},
		{"mentions only boolean", func(s *ServiceConfig) { s.Options[OptionMentionsOnly] = "sometimes" }, OptionMentionsOnly},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := umaTelegramService()
			tc.mutate(svc)
			result := ValidateServiceConfig(svc)
			assert.False(t, result.Valid)
			assert.Contains(t, joinIssues(result.Issues), tc.want)
		})
	}
}

func joinIssues(issues []string) string {
	out := ""
	for _, i := range issues {
		out += i + "\n"
	}
	return out
}

func TestUmaIgnoredOptions_TelegramWebhookSecretPointsAtTheBinding(t *testing.T) {
	svc := umaTelegramService()
	svc.Options["webhook_secret_token"] = "literal-not-read"
	svc.Options["webhook_secret_token_env"] = "SOME_ENV"
	ignored := UmaIgnoredOptions(svc)
	var advice []string
	for _, i := range ignored {
		if i.Option == "webhook_secret_token" || i.Option == "webhook_secret_token_env" {
			advice = append(advice, i.Advice)
		}
	}
	require.Len(t, advice, 2)
	for _, a := range advice {
		assert.Contains(t, a, EnvTelegramWebhookSecret)
	}
	assert.NotContains(t, advice[0], "literal-not-read")

	svc.Options[OptionUmaAdapter] = "twilio.sms"
	for _, i := range UmaIgnoredOptions(svc) {
		if i.Option == "webhook_secret_token" {
			assert.Contains(t, i.Advice, "Telegram option")
		}
	}
}
