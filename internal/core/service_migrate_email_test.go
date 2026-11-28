package core

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core/msgroute"
)

const recipientsMissing = OptionRecipients + " (the addresses http.mail accepts mail for)"

const emailMigrationSecret = "literal-webhook-secret-0123456789" // #nosec G101 -- fixture value

func ticketEmail(options map[string]string, env map[string]string) *ServiceConfig {
	return &ServiceConfig{ID: "support-inbox", Type: "ticket", Adapter: "email", Profile: "inbox", Options: options, Env: env}
}

func TestMigrateTicketEmailIsRegistered(t *testing.T) {
	m, ok := ServiceMigrationFor(ticketEmail(nil, nil))
	require.True(t, ok)
	require.NotNil(t, m)
	assert.Contains(t, RetiredServiceAdapters(), "ticket/email")
	_, ok = ServiceMigrationFor(&ServiceConfig{Type: "ticket", Adapter: "jira"})
	assert.False(t, ok, "the other ticket adapters are not retired")
}

func TestMigrateTicketEmail(t *testing.T) {
	tests := []struct {
		name    string
		options map[string]string
		env     map[string]string
		// want is what the rewritten service must carry, wantEnv its bindings.
		want    map[string]string
		wantEnv map[string]string
		missing []string
		// supply is what an operator adds for the missing names.
		supply func(*ServiceConfig)
	}{
		{
			name: "bearer token from an environment variable",
			options: map[string]string{
				OptionDefaultAction: "triage", OptionAllowedSenders: "*@corp.example, ops@example.com",
				OptionAuthTokenEnv: "SUPPORT_TOKEN", "reply": "comment",
			},
			want: map[string]string{
				OptionUmaAdapter: UmaAdapterHTTPMail, OptionDefaultAction: "triage", OptionAllowedSenders: "*@corp.example, ops@example.com",
				OptionAuthTokenEnv: "SUPPORT_TOKEN", "reply": "none",
			},
			wantEnv: map[string]string{"SUPPORT_TOKEN": "secret:SUPPORT_TOKEN"},
			missing: []string{recipientsMissing},
			supply:  func(s *ServiceConfig) { s.Options[OptionRecipients] = "support@example.com" },
		},
		{
			name:    "hmac implied by a signature secret variable",
			options: map[string]string{OptionDefaultAction: "triage", OptionSignatureSecretEnv: "SUPPORT_HMAC"},
			want:    map[string]string{OptionSignatureSecretEnv: "SUPPORT_HMAC"},
			wantEnv: map[string]string{"SUPPORT_HMAC": "secret:SUPPORT_HMAC"},
			missing: []string{recipientsMissing},
			supply:  func(s *ServiceConfig) { s.Options[OptionRecipients] = "support@example.com" },
		},
		{
			name: "token scheme with its own header",
			options: map[string]string{
				OptionDefaultAction: "triage", OptionAuthScheme: AuthSchemeToken, OptionAuthTokenEnv: "SUPPORT_TOKEN", OptionAuthHeader: "X-Mail-Token",
			},
			want:    map[string]string{OptionAuthScheme: AuthSchemeToken, OptionAuthHeader: "X-Mail-Token"},
			wantEnv: map[string]string{"SUPPORT_TOKEN": "secret:SUPPORT_TOKEN"},
			missing: []string{recipientsMissing},
			supply:  func(s *ServiceConfig) { s.Options[OptionRecipients] = "support@example.com" },
		},
		{
			name: "ed25519 signed with a timestamp the signature covers",
			options: map[string]string{
				OptionDefaultAction: "triage", OptionAuthScheme: AuthSchemeEd25519, OptionSignatureSecretEnv: "SUPPORT_PUBKEY",
			},
			want:    map[string]string{OptionAuthScheme: AuthSchemeEd25519},
			wantEnv: map[string]string{"SUPPORT_PUBKEY": "secret:SUPPORT_PUBKEY"},
			missing: []string{recipientsMissing},
			supply:  func(s *ServiceConfig) { s.Options[OptionRecipients] = "support@example.com" },
		},
		{
			name:    "an existing binding of the variable's name is kept",
			options: map[string]string{OptionDefaultAction: "triage", OptionAuthTokenEnv: "SUPPORT_TOKEN"},
			env:     map[string]string{"SUPPORT_TOKEN": "secret:ANOTHER_NAME"},
			wantEnv: map[string]string{"SUPPORT_TOKEN": "secret:ANOTHER_NAME"},
			missing: []string{recipientsMissing},
			supply:  func(s *ServiceConfig) { s.Options[OptionRecipients] = "support@example.com" },
		},
		{
			name:    "a literal token moves into a binding in the same config",
			options: map[string]string{OptionDefaultAction: "triage", OptionAuthToken: emailMigrationSecret},
			want:    map[string]string{OptionAuthTokenEnv: EnvMailWebhookToken},
			wantEnv: map[string]string{EnvMailWebhookToken: emailMigrationSecret},
			missing: []string{recipientsMissing},
			supply:  func(s *ServiceConfig) { s.Options[OptionRecipients] = "support@example.com" },
		},
		{
			name:    "a literal signature secret goes under the name its option gave, over the variable",
			options: map[string]string{OptionDefaultAction: "triage", OptionSignatureSecret: emailMigrationSecret, OptionSignatureSecretEnv: "SUPPORT_HMAC"},
			env:     map[string]string{"SUPPORT_HMAC": "secret:SUPPORT_HMAC"},
			want:    map[string]string{OptionSignatureSecretEnv: "SUPPORT_HMAC"},
			wantEnv: map[string]string{"SUPPORT_HMAC": emailMigrationSecret},
			missing: []string{recipientsMissing},
			supply:  func(s *ServiceConfig) { s.Options[OptionRecipients] = "support@example.com" },
		},
		{
			name: "a timestamp header the signature does not cover needs consent",
			options: map[string]string{
				OptionDefaultAction: "triage", OptionSignatureSecretEnv: "SUPPORT_HMAC", OptionTimestampHeader: "X-Mail-Timestamp",
			},
			want:    map[string]string{OptionTimestampHeader: "X-Mail-Timestamp"},
			wantEnv: map[string]string{"SUPPORT_HMAC": "secret:SUPPORT_HMAC"},
			missing: []string{recipientsMissing, OptionAuthAllowUnsigned + " or " + OptionAuthPayload + " (the timestamp or replay header is not signed)"},
			supply: func(s *ServiceConfig) {
				s.Options[OptionRecipients] = "support@example.com"
				s.Options[OptionAuthAllowUnsigned] = "true"
			},
		},
		{
			name:    "no request auth at all",
			options: map[string]string{OptionDefaultAction: "triage"},
			missing: []string{recipientsMissing, OptionAuthScheme + " with " + OptionAuthTokenEnv + " or " + OptionSignatureSecretEnv + " (http.mail has no unauthenticated mode)"},
			supply: func(s *ServiceConfig) {
				s.Options[OptionRecipients] = "support@example.com"
				s.Options[OptionAuthTokenEnv] = "SUPPORT_TOKEN"
				s.Env["SUPPORT_TOKEN"] = "secret:SUPPORT_TOKEN"
			},
		},
		{
			name:    "a scheme with no secret named",
			options: map[string]string{OptionDefaultAction: "triage", OptionAuthScheme: AuthSchemeBearer},
			missing: []string{recipientsMissing, OptionAuthTokenEnv},
			supply: func(s *ServiceConfig) {
				s.Options[OptionRecipients] = "support@example.com"
				s.Options[OptionAuthTokenEnv] = "SUPPORT_TOKEN"
				s.Env["SUPPORT_TOKEN"] = "secret:SUPPORT_TOKEN"
			},
		},
		{
			name: "options the retired service had and http.mail does not read are not carried",
			options: map[string]string{
				OptionDefaultAction: "triage", OptionAuthTokenEnv: "SUPPORT_TOKEN", "site": "x", "project": "y", "events": "z",
			},
			missing: []string{recipientsMissing},
			supply:  func(s *ServiceConfig) { s.Options[OptionRecipients] = "support@example.com" },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			old := ticketEmail(tc.options, tc.env)
			before := *old
			beforeOptions := cloneMap(old.Options)
			migrate, ok := ServiceMigrationFor(old)
			require.True(t, ok)
			got, missing := migrate(old)

			assert.Equal(t, "message", got.Type)
			assert.Equal(t, AdapterUma, got.Adapter)
			assert.Equal(t, "support-inbox", got.ID)
			assert.Equal(t, "inbox", got.Profile)
			for k, v := range tc.want {
				assert.Equal(t, v, got.Options[k], k)
			}
			for k, v := range tc.wantEnv {
				assert.Equal(t, v, got.Env[k], k)
			}
			assert.Equal(t, UmaAdapterHTTPMail, got.Options[OptionUmaAdapter])
			assert.Equal(t, "none", got.Options["reply"], "http.mail receives only")
			for _, retired := range []string{OptionAuthToken, OptionSignatureSecret, "site", "project", "events"} {
				assert.NotContains(t, got.Options, retired)
			}
			assert.Equal(t, tc.missing, missing)

			// Nothing of the old service changed, and no secret is in the names.
			assert.Equal(t, before.Type, old.Type)
			assert.Equal(t, beforeOptions, old.Options)
			assert.NotContains(t, strings.Join(missing, "\n"), emailMigrationSecret)
			assert.NotContains(t, strings.Join(missing, "\n"), "secret:")

			// Supplying the missing names makes it valid.
			if got.Env == nil {
				got.Env = map[string]string{}
			}
			tc.supply(got)
			result := ValidateServiceConfig(got)
			assert.True(t, result.Valid, "issues: %v", result.Issues)
			spec, known := UmaAdapterSpecForService(got)
			assert.True(t, known)
			assert.True(t, spec.ReceiveOnly)
			assert.Empty(t, UmaIgnoredOptions(got), "nothing carried is ignored by the bridge")
		})
	}
}

func cloneMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func TestMigrateTicketEmailKeepsTheRouteTable(t *testing.T) {
	old := ticketEmail(map[string]string{OptionAuthTokenEnv: "SUPPORT_TOKEN", OptionAllowedSenders: "*@corp.example"}, nil)
	old.Labels = map[string]string{"team": "support"}
	old.Description = "support inbox"
	old.Routing = &msgroute.Config{Routes: []msgroute.Route{{Match: msgroute.TerminalMatch, Action: "triage"}}}
	got, missing := migrateTicketEmail(old)
	require.NotNil(t, got.Routing)
	assert.NotSame(t, old.Routing, got.Routing, "the old service is not shared with the new")
	assert.Equal(t, old.Routing.Routes, got.Routing.Routes)
	assert.Empty(t, got.Options[OptionDefaultAction], "routing and default_action are exclusive")
	assert.Equal(t, map[string]string{"team": "support"}, got.Labels)
	assert.Equal(t, "support inbox", got.Description)
	assert.Equal(t, []string{recipientsMissing}, missing)
	got.Options[OptionRecipients] = "support@example.com"
	result := ValidateServiceConfig(got)
	assert.True(t, result.Valid, "issues: %v", result.Issues)
}
