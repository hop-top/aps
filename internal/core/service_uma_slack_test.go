package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func umaSlackService() *ServiceConfig {
	return &ServiceConfig{
		ID:      "slack-uma",
		Type:    "message",
		Adapter: "uma",
		Profile: "assistant",
		Env: map[string]string{
			EnvSlackBotToken:      "secret:SLACK_BOT_TOKEN",
			EnvSlackSigningSecret: "secret:SLACK_SIGNING_SECRET",
		},
		Options: map[string]string{
			OptionUmaAdapter:     "slack.chat",
			OptionSlackTeamID:    "T0123ABCD",
			OptionSlackBotUserID: "U0BOT0001",
			"default_action":     "triage",
			"receive":            "webhook",
			"reply":              "text",
		},
	}
}

func TestValidateServiceConfig_UmaSlackValid(t *testing.T) {
	result := ValidateServiceConfig(umaSlackService())
	assert.True(t, result.Valid, "issues: %v", result.Issues)

	svc := umaSlackService()
	svc.Options[OptionSlackAppID] = "A0APP0001"
	svc.Options[OptionSlackRequireMention] = "true"
	assert.True(t, ValidateServiceConfig(svc).Valid)
}

func TestValidateServiceConfig_UmaSlackIssues(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ServiceConfig)
		want   string
	}{
		{"team required", func(s *ServiceConfig) { delete(s.Options, OptionSlackTeamID) }, "requires option team_id"},
		{"team shape", func(s *ServiceConfig) { s.Options[OptionSlackTeamID] = "t0123" }, "team_id must be a Slack ID"},
		{"bot user required", func(s *ServiceConfig) { delete(s.Options, OptionSlackBotUserID) }, "requires option bot_user_id"},
		{"bot user shape", func(s *ServiceConfig) { s.Options[OptionSlackBotUserID] = "bot" }, "bot_user_id must be a Slack ID"},
		{"app shape", func(s *ServiceConfig) { s.Options[OptionSlackAppID] = "app" }, "app_id must be a Slack ID"},
		{"bot token binding", func(s *ServiceConfig) { delete(s.Env, EnvSlackBotToken) }, "missing env binding SLACK_BOT_TOKEN"},
		{"signing secret binding", func(s *ServiceConfig) { delete(s.Env, EnvSlackSigningSecret) }, "missing env binding SLACK_SIGNING_SECRET"},
		{"polling", func(s *ServiceConfig) { s.Options["receive"] = "polling" }, "Socket Mode is not hosted"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := umaSlackService()
			tc.mutate(svc)
			result := ValidateServiceConfig(svc)
			assert.False(t, result.Valid)
			assert.Contains(t, issuesOf(svc), tc.want)
		})
	}
}

func TestUmaSlackSpec(t *testing.T) {
	spec, ok := UmaAdapterSpecFor("slack.chat")
	require.True(t, ok)
	assert.Equal(t, "slack", spec.PlatformFor(nil))
	assert.False(t, spec.ReceiveOnly)
	assert.False(t, spec.GenericWebhook)
	assert.Equal(t, []string{"SLACK_BOT_TOKEN", "SLACK_SIGNING_SECRET"}, spec.RequiredEnv)
}

func TestDescribeServiceRuntime_UmaSlackVerifiesTheProviderSignature(t *testing.T) {
	svc := umaSlackService()
	info := DescribeServiceRuntime(svc)
	assert.Equal(t, "HTTP POST /services/slack-uma/webhook (uma verifies the provider signature)", info.Receives)
	assert.Equal(t, "uma/slack.chat", info.Metadata.Provider)
	assert.Equal(t, "webhook", info.Metadata.ReceiveMode)
}

func TestUmaIgnoredOptions_SlackReadsItsOwnOptions(t *testing.T) {
	svc := umaSlackService()
	svc.Options[OptionSlackRequireMention] = "true"
	svc.Options[OptionSlackAppID] = "A0APP0001"
	assert.Empty(t, UmaIgnoredOptions(svc), "bot_user_id, require_bot_mention and app_id are read")

	svc.Options["dedup_ttl"] = "5m"
	svc.Options["signing_secret_env"] = "SS"
	svc.Options["from"] = "+15558675310"
	svc.Options["webhook_url"] = "https://hooks.example.com/x"
	assert.ElementsMatch(t, []string{"dedup_ttl", "signing_secret_env", "from", "webhook_url"}, ignoredKeys(svc))
	for _, hit := range UmaIgnoredOptions(svc) {
		if hit.Option == "signing_secret_env" {
			assert.Contains(t, hit.Advice, EnvSlackSigningSecret)
		}
	}
}
