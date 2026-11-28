package core

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func umaTeamsService() *ServiceConfig {
	return &ServiceConfig{
		ID: "teams-uma", Type: "message", Adapter: AdapterUma, Profile: "assistant",
		Env: map[string]string{
			EnvTeamsAppID:       "secret:TEAMS_APP_ID",
			EnvTeamsAppPassword: "secret:TEAMS_APP_PASSWORD",
		},
		Options: map[string]string{
			OptionUmaAdapter:      UmaAdapterTeams,
			OptionTeamsTenantID:   "66666666-7777-8888-9999-000000000000",
			OptionTeamsServiceURL: "https://smba.trafficmanager.net/teams/",
			"default_action":      "triage",
			"receive":             "webhook",
			"reply":               "text",
		},
	}
}

func TestValidateServiceConfig_UmaTeamsValid(t *testing.T) {
	result := ValidateServiceConfig(umaTeamsService())
	assert.True(t, result.Valid, "issues: %v", result.Issues)

	cert := umaTeamsService()
	delete(cert.Env, EnvTeamsAppPassword)
	cert.Env[EnvTeamsCertificate] = "secret:TEAMS_CERT"
	cert.Env[EnvTeamsPrivateKey] = "secret:TEAMS_KEY"
	result = ValidateServiceConfig(cert)
	assert.True(t, result.Valid, "a certificate credential is accepted: %v", result.Issues)
}

func TestValidateServiceConfig_UmaTeamsIssues(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ServiceConfig)
		want   string
	}{
		{"tenant required", func(s *ServiceConfig) { delete(s.Options, OptionTeamsTenantID) }, "tenant_id"},
		{"tenant is a guid", func(s *ServiceConfig) { s.Options[OptionTeamsTenantID] = "contoso" }, "tenant_id"},
		{"service url required", func(s *ServiceConfig) { delete(s.Options, OptionTeamsServiceURL) }, "service_url"},
		{"service url https", func(s *ServiceConfig) { s.Options[OptionTeamsServiceURL] = "http://smba.example.com/" }, "service_url"},
		{"service url without credentials", func(s *ServiceConfig) { s.Options[OptionTeamsServiceURL] = "https://u:p@smba.example.com/" }, "service_url"},
		{"service url without query", func(s *ServiceConfig) { s.Options[OptionTeamsServiceURL] = "https://smba.example.com/?a=1" }, "service_url"},
		{"app id binding", func(s *ServiceConfig) { delete(s.Env, EnvTeamsAppID) }, "missing env binding TEAMS_APP_ID"},
		{"no credential", func(s *ServiceConfig) { delete(s.Env, EnvTeamsAppPassword) }, "missing env binding TEAMS_APP_PASSWORD"},
		{"secret and certificate", func(s *ServiceConfig) {
			s.Env[EnvTeamsCertificate] = "secret:C"
			s.Env[EnvTeamsPrivateKey] = "secret:K"
		}, "not both"},
		{"certificate without key", func(s *ServiceConfig) {
			delete(s.Env, EnvTeamsAppPassword)
			s.Env[EnvTeamsCertificate] = "secret:C"
		}, "both TEAMS_APP_CERTIFICATE and TEAMS_APP_PRIVATE_KEY"},
		{"default action required", func(s *ServiceConfig) { delete(s.Options, "default_action") }, "default_action"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := umaTeamsService()
			tt.mutate(svc)
			result := ValidateServiceConfig(svc)
			assert.False(t, result.Valid)
			assert.Contains(t, strings.Join(result.Issues, "\n"), tt.want)
		})
	}
}

func TestDescribeServiceRuntime_UmaTeamsVerifiesTheBotFrameworkToken(t *testing.T) {
	svc := umaTeamsService()
	info := DescribeServiceRuntime(svc)
	assert.Equal(t, "HTTP POST /services/"+svc.ID+"/webhook (uma verifies the Bot Framework token)", info.Receives)
	assert.Equal(t, "uma/microsoft.teams", info.Metadata.Provider)
	spec, ok := UmaAdapterSpecFor(UmaAdapterTeams)
	require.True(t, ok)
	assert.Equal(t, "teams", spec.PlatformFor(svc.Options))
}

func TestUmaIgnoredOptions_TeamsNativeOptions(t *testing.T) {
	svc := umaTeamsService()
	svc.Options["app_id"] = "11111111-2222-3333-4444-555555555555"
	svc.Options["teams_token_url"] = "https://login.example.com/token"
	got := make([]string, 0, 2)
	for _, o := range UmaIgnoredOptions(svc) {
		got = append(got, o.Option)
	}
	assert.ElementsMatch(t, []string{"app_id", "teams_token_url"}, got,
		"tenant_id and service_url are read by microsoft.teams, the native-only options are not")

	other := umaTwilioSMSService()
	other.Options[OptionTeamsTenantID] = svc.Options[OptionTeamsTenantID]
	names := make([]string, 0, 4)
	for _, o := range UmaIgnoredOptions(other) {
		names = append(names, o.Option)
	}
	assert.Contains(t, names, OptionTeamsTenantID, "another uma adapter ignores tenant_id")
}
