package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func nativeSlackService(options, env map[string]string) *ServiceConfig {
	opts := map[string]string{
		"default_action":   "assistant=triage",
		"allowed_channels": "C012CHAN",
		"reply":            "text",
	}
	for k, v := range options {
		if v == "-" {
			delete(opts, k)
			continue
		}
		opts[k] = v
	}
	bindings := map[string]string{
		EnvSlackBotToken:      "secret:SLACK_BOT_TOKEN",
		EnvSlackSigningSecret: "secret:SLACK_SIGNING_SECRET",
	}
	for k, v := range env {
		if v == "-" {
			delete(bindings, k)
			continue
		}
		bindings[k] = v
	}
	return &ServiceConfig{
		ID: "slack-support", Type: "message", Adapter: "slack", Profile: "assistant",
		Env: bindings, Options: opts,
	}
}

func TestMigrateNativeSlack(t *testing.T) {
	const (
		secretLiteral = "signing-secret-literal-value"
		tokenLiteral  = "xoxb-literal-token-value"
	)
	botUser := map[string]string{OptionSlackBotUserID: "U012BOT"}
	merge := func(base map[string]string, more map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range more {
			out[k] = v
		}
		return out
	}
	tests := []struct {
		name        string
		options     map[string]string
		env         map[string]string
		wantMissing []string
		wantSecret  string
		wantOptions map[string]string // options that must be exactly this after the move
		gone        []string          // options that must be gone
	}{
		{
			name:        "bindings and bot user carry over; the workspace is reported",
			options:     botUser,
			wantSecret:  "secret:SLACK_SIGNING_SECRET",
			wantMissing: []string{OptionSlackTeamID},
			wantOptions: map[string]string{OptionSlackBotUserID: "U012BOT", "allowed_channels": "C012CHAN", "reply": "text"},
		},
		{
			name:        "require_bot_mention and app_id carry over",
			options:     merge(botUser, map[string]string{OptionSlackRequireMention: "true", OptionSlackAppID: "A012APP"}),
			wantSecret:  "secret:SLACK_SIGNING_SECRET",
			wantMissing: []string{OptionSlackTeamID},
			wantOptions: map[string]string{OptionSlackRequireMention: "true", OptionSlackAppID: "A012APP"},
		},
		{
			name:        "bot_user_id absent is reported",
			wantSecret:  "secret:SLACK_SIGNING_SECRET",
			wantMissing: []string{OptionSlackTeamID, OptionSlackBotUserID},
		},
		{
			name:        "bot_user_id of the wrong shape is reported with its form",
			options:     map[string]string{OptionSlackBotUserID: "bot"},
			wantSecret:  "secret:SLACK_SIGNING_SECRET",
			wantMissing: []string{OptionSlackTeamID, "bot_user_id (the app's bot user ID, such as U0123)"},
		},
		{
			name:        "app_id of the wrong shape is reported",
			options:     merge(botUser, map[string]string{OptionSlackAppID: "app"}),
			wantSecret:  "secret:SLACK_SIGNING_SECRET",
			wantMissing: []string{OptionSlackTeamID, "app_id (the app ID, such as A0123)"},
		},
		{
			name:        "team_id already set and valid is carried",
			options:     merge(botUser, map[string]string{OptionSlackTeamID: "T012TEAM"}),
			wantSecret:  "secret:SLACK_SIGNING_SECRET",
			wantOptions: map[string]string{OptionSlackTeamID: "T012TEAM"},
		},
		{
			name:        "literal signing_secret option moves to the binding and wins over a reference",
			options:     merge(botUser, map[string]string{"signing_secret": secretLiteral}),
			wantSecret:  secretLiteral,
			wantMissing: []string{OptionSlackTeamID},
			gone:        []string{"signing_secret"},
		},
		{
			name:        "a literal binding wins over signing_secret_env",
			options:     merge(botUser, map[string]string{"signing_secret_env": "SLACK_HOOK"}),
			env:         map[string]string{EnvSlackSigningSecret: secretLiteral},
			wantSecret:  secretLiteral,
			wantMissing: []string{OptionSlackTeamID},
			gone:        []string{"signing_secret_env"},
		},
		{
			name:        "signing_secret_env names a variable, bound by reference over a bound reference",
			options:     merge(botUser, map[string]string{"signing_secret_env": "SLACK_HOOK"}),
			wantSecret:  "secret:SLACK_HOOK",
			wantMissing: []string{OptionSlackTeamID},
			gone:        []string{"signing_secret_env"},
		},
		{
			name:        "signing_secret_env alone is enough",
			options:     merge(botUser, map[string]string{"signing_secret_env": "SLACK_HOOK"}),
			env:         map[string]string{EnvSlackSigningSecret: "-"},
			wantSecret:  "secret:SLACK_HOOK",
			wantMissing: []string{OptionSlackTeamID},
		},
		{
			name:        "no signing secret anywhere is reported",
			options:     botUser,
			env:         map[string]string{EnvSlackSigningSecret: "-"},
			wantMissing: []string{EnvSlackSigningSecret, OptionSlackTeamID},
		},
		{
			name:        "bot token never bound is reported",
			options:     botUser,
			env:         map[string]string{EnvSlackBotToken: "-"},
			wantSecret:  "secret:SLACK_SIGNING_SECRET",
			wantMissing: []string{EnvSlackBotToken, OptionSlackTeamID},
		},
		{
			name:        "a literal bot token carries over untouched",
			options:     botUser,
			env:         map[string]string{EnvSlackBotToken: tokenLiteral},
			wantSecret:  "secret:SLACK_SIGNING_SECRET",
			wantMissing: []string{OptionSlackTeamID},
		},
		{
			name: "options only the native provider read are dropped",
			options: merge(botUser, map[string]string{
				"dedup_ttl": "24h", "slack_api_base_url": "https://slack.test/api", "provider": "slack",
				"receive": "polling", "auth_scheme": "slack-signing-secret",
			}),
			wantSecret:  "secret:SLACK_SIGNING_SECRET",
			wantMissing: []string{OptionSlackTeamID},
			gone:        []string{"dedup_ttl", "slack_api_base_url", "provider", "receive", "auth_scheme"},
		},
		{
			name:        "receive webhook is kept",
			options:     merge(botUser, map[string]string{"receive": "webhook"}),
			wantSecret:  "secret:SLACK_SIGNING_SECRET",
			wantMissing: []string{OptionSlackTeamID},
			wantOptions: map[string]string{"receive": "webhook"},
		},
		{
			name:        "another generic auth scheme is left to its warning",
			options:     merge(botUser, map[string]string{"auth_scheme": "bearer", "auth_token_env": "TOK"}),
			wantSecret:  "secret:SLACK_SIGNING_SECRET",
			wantMissing: []string{OptionSlackTeamID},
			wantOptions: map[string]string{"auth_scheme": "bearer"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := nativeSlackService(tc.options, tc.env)
			before := cloneServiceConfig(svc)
			plan := requireMigration(t, svc)

			assert.Equal(t, "message/slack", plan.From)
			assert.Equal(t, umaKeySlack, plan.UmaAdapter)
			assert.Equal(t, tc.wantMissing, plan.Missing)
			assert.Equal(t, tc.wantSecret, plan.Service.Env[EnvSlackSigningSecret])
			assert.Equal(t, svc.Env[EnvSlackBotToken], plan.Service.Env[EnvSlackBotToken], "the bot token binding carries over")
			for key, want := range tc.wantOptions {
				assert.Equal(t, want, plan.Service.Options[key], key)
			}
			for _, key := range tc.gone {
				assert.NotContains(t, plan.Service.Options, key)
			}
			for _, key := range []string{"default_action", "allowed_channels", "reply"} {
				assert.Equal(t, svc.Options[key], plan.Service.Options[key], key)
			}
			assert.Equal(t, before, svc, "the planned service is not changed")
			requireNoSecretIn(t, plan.Missing, secretLiteral, tokenLiteral)

			supplyMissing(t, plan.Service, plan.Missing, map[string]string{
				OptionSlackTeamID: "T012TEAM", OptionSlackBotUserID: "U012BOT", OptionSlackAppID: "A012APP",
			})
			result := ValidateServiceConfig(plan.Service)
			assert.True(t, result.Valid, "issues: %v", result.Issues)
		})
	}
}

func TestMigrateNativeSlack_IsIdempotentAndRetiresTheOldPair(t *testing.T) {
	plan := requireMigration(t, nativeSlackService(nil, nil))
	_, ok := PlanServiceMigration(plan.Service)
	assert.False(t, ok)
	assert.Contains(t, RetiredServiceAdapters(), "message/slack")
	result := ValidateServiceConfig(nativeSlackService(nil, nil))
	require.False(t, result.Valid)
	require.Len(t, result.Issues, 1)
	assert.Contains(t, result.Issues[0], "retired")
	assert.Contains(t, result.Issues[0], MigrateServicesCommand)
}
