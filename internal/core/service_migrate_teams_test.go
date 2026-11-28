package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testTeamsTenant     = "f8cdef31-a31e-4b4a-93e4-5f571e91255a"
	testTeamsServiceURL = "https://smba.trafficmanager.net/teams/"
)

func nativeTeamsService(options, env map[string]string) *ServiceConfig {
	opts := map[string]string{
		"default_action":   "assistant=triage",
		"allowed_channels": "19:abc123@thread.tacv2",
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
		EnvTeamsAppID:       "secret:TEAMS_APP_ID",
		EnvTeamsAppPassword: "secret:TEAMS_APP_PASSWORD",
	}
	for k, v := range env {
		if v == "-" {
			delete(bindings, k)
			continue
		}
		bindings[k] = v
	}
	return &ServiceConfig{
		ID: "teams-support", Type: "message", Adapter: "teams", Profile: "assistant",
		Env: bindings, Options: opts,
	}
}

func TestMigrateNativeTeams(t *testing.T) {
	const passwordLiteral = "client-secret-literal-value"
	tenant := map[string]string{OptionTeamsTenantID: testTeamsTenant}
	merge := func(base, more map[string]string) map[string]string {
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
		wantAppID   string
		gone        []string
		kept        map[string]string
	}{
		{
			name:        "bindings and tenant carry over; service_url is reported, never defaulted",
			options:     tenant,
			wantAppID:   "secret:TEAMS_APP_ID",
			wantMissing: []string{OptionTeamsServiceURL},
			kept:        tenant,
		},
		{
			name:        "tenant_id absent is reported with service_url",
			wantAppID:   "secret:TEAMS_APP_ID",
			wantMissing: []string{OptionTeamsTenantID, OptionTeamsServiceURL},
		},
		{
			name:        "a tenant that is not a GUID is reported with its form and kept until replaced",
			options:     map[string]string{OptionTeamsTenantID: "contoso.onmicrosoft.com"},
			wantAppID:   "secret:TEAMS_APP_ID",
			wantMissing: []string{"tenant_id (the Microsoft Entra tenant ID, a GUID)", OptionTeamsServiceURL},
			kept:        map[string]string{OptionTeamsTenantID: "contoso.onmicrosoft.com"},
		},
		{
			name:      "service_url already set and valid is carried",
			options:   merge(tenant, map[string]string{OptionTeamsServiceURL: testTeamsServiceURL}),
			wantAppID: "secret:TEAMS_APP_ID",
			kept:      map[string]string{OptionTeamsServiceURL: testTeamsServiceURL},
		},
		{
			name:        "service_url that is not https is reported",
			options:     merge(tenant, map[string]string{OptionTeamsServiceURL: "http://smba.example.test/"}),
			wantAppID:   "secret:TEAMS_APP_ID",
			wantMissing: []string{OptionTeamsServiceURL},
		},
		{
			name:        "app_id option moves to the binding when none is bound",
			options:     merge(tenant, map[string]string{"app_id": "secret:BOT_APP"}),
			env:         map[string]string{EnvTeamsAppID: "-"},
			wantAppID:   "secret:BOT_APP",
			wantMissing: []string{OptionTeamsServiceURL},
			gone:        []string{"app_id"},
		},
		{
			name:        "a literal app_id option moves too",
			options:     merge(tenant, map[string]string{"app_id": "11111111-2222-3333-4444-555555555555"}),
			env:         map[string]string{EnvTeamsAppID: "-"},
			wantAppID:   "11111111-2222-3333-4444-555555555555",
			wantMissing: []string{OptionTeamsServiceURL},
			gone:        []string{"app_id"},
		},
		{
			name:        "app_id_env names a variable, bound by reference",
			options:     merge(tenant, map[string]string{"app_id_env": "BOT_APP_ID"}),
			env:         map[string]string{EnvTeamsAppID: "-"},
			wantAppID:   "secret:BOT_APP_ID",
			wantMissing: []string{OptionTeamsServiceURL},
			gone:        []string{"app_id_env"},
		},
		{
			name:        "an app id already bound wins over the options",
			options:     merge(tenant, map[string]string{"app_id": "secret:OTHER", "app_id_env": "OTHER_ENV"}),
			wantAppID:   "secret:TEAMS_APP_ID",
			wantMissing: []string{OptionTeamsServiceURL},
			gone:        []string{"app_id", "app_id_env"},
		},
		{
			name:        "no app id anywhere is reported",
			options:     tenant,
			env:         map[string]string{EnvTeamsAppID: "-"},
			wantMissing: []string{EnvTeamsAppID, OptionTeamsServiceURL},
		},
		{
			name:        "no client secret is reported",
			options:     tenant,
			env:         map[string]string{EnvTeamsAppPassword: "-"},
			wantAppID:   "secret:TEAMS_APP_ID",
			wantMissing: []string{EnvTeamsAppPassword, OptionTeamsServiceURL},
		},
		{
			name:      "a literal client secret carries over",
			options:   merge(tenant, map[string]string{OptionTeamsServiceURL: testTeamsServiceURL}),
			env:       map[string]string{EnvTeamsAppPassword: passwordLiteral},
			wantAppID: "secret:TEAMS_APP_ID",
		},
		{
			name:      "a certificate pair stands in for the client secret",
			options:   merge(tenant, map[string]string{OptionTeamsServiceURL: testTeamsServiceURL}),
			env:       map[string]string{EnvTeamsAppPassword: "-", EnvTeamsCertificate: "secret:CERT", EnvTeamsPrivateKey: "secret:KEY"},
			wantAppID: "secret:TEAMS_APP_ID",
		},
		{
			name:        "options only the native provider read are dropped",
			options:     merge(tenant, map[string]string{"teams_token_url": "https://login.example.test/token", "receive": "polling"}),
			wantAppID:   "secret:TEAMS_APP_ID",
			wantMissing: []string{OptionTeamsServiceURL},
			gone:        []string{"teams_token_url", "receive"},
		},
		{
			name:        "receive webhook is kept",
			options:     merge(tenant, map[string]string{"receive": "webhook"}),
			wantAppID:   "secret:TEAMS_APP_ID",
			wantMissing: []string{OptionTeamsServiceURL},
			kept:        map[string]string{"receive": "webhook"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := nativeTeamsService(tc.options, tc.env)
			before := cloneServiceConfig(svc)
			plan := requireMigration(t, svc)

			assert.Equal(t, "message/teams", plan.From)
			assert.Equal(t, UmaAdapterTeams, plan.UmaAdapter)
			assert.Equal(t, tc.wantMissing, plan.Missing)
			assert.Equal(t, tc.wantAppID, plan.Service.Env[EnvTeamsAppID])
			assert.Equal(t, svc.Env[EnvTeamsAppPassword], plan.Service.Env[EnvTeamsAppPassword], "the client secret binding carries over")
			for key, want := range tc.kept {
				assert.Equal(t, want, plan.Service.Options[key], key)
			}
			for _, key := range tc.gone {
				assert.NotContains(t, plan.Service.Options, key)
			}
			for _, key := range []string{"default_action", "allowed_channels", "reply"} {
				assert.Equal(t, svc.Options[key], plan.Service.Options[key], key)
			}
			assert.Equal(t, before, svc, "the planned service is not changed")
			requireNoSecretIn(t, plan.Missing, passwordLiteral)

			supplyMissing(t, plan.Service, plan.Missing, map[string]string{
				OptionTeamsTenantID: testTeamsTenant, OptionTeamsServiceURL: testTeamsServiceURL,
			})
			result := ValidateServiceConfig(plan.Service)
			assert.True(t, result.Valid, "issues: %v", result.Issues)
		})
	}
}

func TestMigrateNativeTeams_IsIdempotentAndRetiresTheOldPair(t *testing.T) {
	plan := requireMigration(t, nativeTeamsService(nil, nil))
	_, ok := PlanServiceMigration(plan.Service)
	assert.False(t, ok)
	assert.Contains(t, RetiredServiceAdapters(), "message/teams")
	result := ValidateServiceConfig(nativeTeamsService(nil, nil))
	require.False(t, result.Valid)
	require.Len(t, result.Issues, 1)
	assert.Contains(t, result.Issues[0], "retired")
	assert.Contains(t, result.Issues[0], MigrateServicesCommand)
}
