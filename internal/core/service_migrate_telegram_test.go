package core

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func nativeTelegramService(options, env map[string]string) *ServiceConfig {
	opts := map[string]string{
		"default_action": "assistant=reply",
		"allowed_chats":  "-1001234567890",
		"reply":          "text",
		"receive":        "webhook",
	}
	for k, v := range options {
		if v == "-" {
			delete(opts, k)
			continue
		}
		opts[k] = v
	}
	bindings := map[string]string{EnvTelegramBotToken: "secret:TELEGRAM_BOT_TOKEN"}
	for k, v := range env {
		if v == "-" {
			delete(bindings, k)
			continue
		}
		bindings[k] = v
	}
	return &ServiceConfig{
		ID: "support-bot", Type: "message", Adapter: "telegram", Profile: "assistant",
		Env: bindings, Options: opts,
	}
}

func TestMigrateNativeTelegram(t *testing.T) {
	secretMissing := EnvTelegramWebhookSecret + " (at least 16 bytes)"
	const long = "0123456789abcdef" // 16 bytes
	const short = "0123456789abcde" // 15 bytes
	tests := []struct {
		name        string
		options     map[string]string
		env         map[string]string
		wantMissing []string
		// wantSecret is the TELEGRAM_WEBHOOK_SECRET_TOKEN binding after the move.
		wantSecret string
	}{
		{
			name:        "literal secret of 16 bytes moves to the binding",
			options:     map[string]string{"webhook_secret_token": long},
			wantSecret:  long,
			wantMissing: []string{OptionBotUsername},
		},
		{
			name:        "literal secret of 256 bytes moves",
			options:     map[string]string{"webhook_secret_token": strings.Repeat("s", 256)},
			wantSecret:  strings.Repeat("s", 256),
			wantMissing: []string{OptionBotUsername},
		},
		{
			name:        "literal secret is trimmed",
			options:     map[string]string{"webhook_secret_token": "  " + long + "\t"},
			wantSecret:  long,
			wantMissing: []string{OptionBotUsername},
		},
		{
			name:        "literal secret of 15 bytes is reported missing with its reason",
			options:     map[string]string{"webhook_secret_token": short},
			wantMissing: []string{secretMissing, OptionBotUsername},
		},
		{
			name:        "literal secret with a newline is reported missing",
			options:     map[string]string{"webhook_secret_token": long + "\nx"},
			wantMissing: []string{secretMissing, OptionBotUsername},
		},
		{
			name:        "secret named by an environment variable is bound by reference",
			options:     map[string]string{"webhook_secret_token_env": "TG_HOOK_SECRET"},
			wantSecret:  "secret:TG_HOOK_SECRET",
			wantMissing: []string{OptionBotUsername},
		},
		{
			name:        "a qualifying literal wins over the variable",
			options:     map[string]string{"webhook_secret_token": long, "webhook_secret_token_env": "TG_HOOK_SECRET"},
			wantSecret:  long,
			wantMissing: []string{OptionBotUsername},
		},
		{
			name:        "a short literal is not replaced by the variable",
			options:     map[string]string{"webhook_secret_token": short, "webhook_secret_token_env": "TG_HOOK_SECRET"},
			wantMissing: []string{secretMissing, OptionBotUsername},
		},
		{
			name:        "no secret on a webhook service is reported missing",
			wantMissing: []string{secretMissing, OptionBotUsername},
		},
		{
			name:        "no secret on a polling service needs none",
			options:     map[string]string{"receive": "polling"},
			wantMissing: []string{OptionBotUsername},
		},
		{
			name:        "a short literal on a polling service is dropped, not reported",
			options:     map[string]string{"receive": "polling", "webhook_secret_token": short},
			wantMissing: []string{OptionBotUsername},
		},
		{
			name:        "a qualifying literal on a polling service still moves",
			options:     map[string]string{"receive": "polling", "webhook_secret_token": long},
			wantSecret:  long,
			wantMissing: []string{OptionBotUsername},
		},
		{
			name:        "receive unset is a webhook service",
			options:     map[string]string{"receive": "-"},
			wantMissing: []string{secretMissing, OptionBotUsername},
		},
		{
			name:        "an existing secret binding is kept",
			env:         map[string]string{EnvTelegramWebhookSecret: "secret:ALREADY"},
			wantSecret:  "secret:ALREADY",
			wantMissing: []string{OptionBotUsername},
		},
		{
			name:        "a bot token never bound is reported missing",
			options:     map[string]string{"webhook_secret_token": long},
			env:         map[string]string{EnvTelegramBotToken: "-"},
			wantSecret:  long,
			wantMissing: []string{EnvTelegramBotToken, OptionBotUsername},
		},
		{
			name:        "a literal bot token carries over untouched",
			options:     map[string]string{"webhook_secret_token": long},
			env:         map[string]string{EnvTelegramBotToken: "123456:literal-token"},
			wantSecret:  long,
			wantMissing: []string{OptionBotUsername},
		},
		{
			name:       "a bot username already set is carried",
			options:    map[string]string{"webhook_secret_token": long, OptionBotUsername: "aps_test_bot"},
			wantSecret: long,
		},
		{
			name:        "a bot username that is not one is reported missing",
			options:     map[string]string{"webhook_secret_token": long, OptionBotUsername: "plainname"},
			wantSecret:  long,
			wantMissing: []string{OptionBotUsername},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := nativeTelegramService(tc.options, tc.env)
			before := cloneServiceConfig(svc)
			plan := requireMigration(t, svc)

			assert.Equal(t, "message/telegram", plan.From)
			assert.Equal(t, UmaAdapterTelegram, plan.UmaAdapter)
			assert.Equal(t, tc.wantMissing, plan.Missing)
			assert.Equal(t, tc.wantSecret, plan.Service.Env[EnvTelegramWebhookSecret])
			assert.Equal(t, svc.Env[EnvTelegramBotToken], plan.Service.Env[EnvTelegramBotToken], "the bot token binding carries over")
			for _, native := range []string{"webhook_secret_token", "webhook_secret_token_env"} {
				assert.NotContains(t, plan.Service.Options, native, "a native secret option is not left behind")
			}
			// What aps owns is untouched.
			for _, key := range []string{"default_action", "allowed_chats", "reply"} {
				assert.Equal(t, svc.Options[key], plan.Service.Options[key], key)
			}
			assert.Equal(t, svc.Options["receive"], plan.Service.Options["receive"])
			assert.Equal(t, svc.Profile, plan.Service.Profile)
			assert.Equal(t, svc, before, "the planned service is not changed")
			requireNoSecretIn(t, plan.Missing, long, short, "123456:literal-token")

			// Once the missing names are supplied, the service validates.
			supplyMissing(t, plan.Service, plan.Missing, map[string]string{OptionBotUsername: "aps_test_bot"})
			result := ValidateServiceConfig(plan.Service)
			assert.True(t, result.Valid, "issues: %v", result.Issues)
		})
	}
}

func TestMigrateNativeTelegram_IsIdempotentAndRetiresTheOldPair(t *testing.T) {
	plan := requireMigration(t, nativeTelegramService(map[string]string{"webhook_secret_token": "0123456789abcdef"}, nil))
	_, ok := PlanServiceMigration(plan.Service)
	assert.False(t, ok, "a migrated service has nothing left to migrate")

	issue, retired := RetiredServiceIssue(nativeTelegramService(nil, nil))
	require.True(t, retired)
	assert.Contains(t, issue, "message/telegram")
	assert.Contains(t, RetiredServiceAdapters(), "message/telegram")
	result := ValidateServiceConfig(nativeTelegramService(nil, nil))
	require.False(t, result.Valid)
	require.Len(t, result.Issues, 1)
	assert.Contains(t, result.Issues[0], "retired")
	assert.Contains(t, result.Issues[0], MigrateServicesCommand)
}
