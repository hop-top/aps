package core

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func umaIMAPMailService() *ServiceConfig {
	return &ServiceConfig{
		ID: "mail-imap", Type: "message", Adapter: AdapterUma, Profile: "assistant",
		Env: map[string]string{EnvIMAPUsername: "support@example.com", EnvIMAPPassword: "secret:IMAP_PASSWORD"},
		Options: map[string]string{
			OptionUmaAdapter: UmaAdapterIMAPMail, OptionMailAddress: "support@example.com",
			OptionIMAPHost: "imap.example.com", OptionSMTPHost: "smtp.example.com",
			"default_action": "triage", "reply": "text", OptionAllowedSenders: "*@example.org",
		},
	}
}

func umaSMTPMailService() *ServiceConfig {
	return &ServiceConfig{
		ID: "mail-mx", Type: "message", Adapter: AdapterUma, Profile: "assistant",
		Env: map[string]string{EnvSMTPUsername: "relay-user", EnvSMTPPassword: "secret:SMTP_PASSWORD"},
		Options: map[string]string{
			OptionUmaAdapter: UmaAdapterSMTPMail, OptionSMTPListen: "127.0.0.1:2525",
			OptionRecipients: "support@example.com", OptionMailAddress: "support@example.com",
			OptionRelayHost: "relay.example.com", "default_action": "triage", "reply": "text",
			OptionAllowedSenders: "*@example.org",
		},
	}
}

func umaGoogleMailService() *ServiceConfig {
	return &ServiceConfig{
		ID: "mail-gmail", Type: "message", Adapter: AdapterUma, Profile: "assistant",
		Env: map[string]string{
			EnvGoogleClientID: "secret:GOOGLE_CLIENT_ID", EnvGoogleRefreshToken: "secret:GOOGLE_REFRESH_TOKEN",
		},
		Options: map[string]string{
			OptionUmaAdapter: UmaAdapterGoogleMail, "default_action": "triage", "reply": "text", OptionAllowedSenders: "*@example.org",
		},
	}
}

func umaMicrosoftMailService() *ServiceConfig {
	return &ServiceConfig{
		ID: "mail-graph", Type: "message", Adapter: AdapterUma, Profile: "assistant",
		Env: map[string]string{
			EnvMicrosoftClientID: "secret:MICROSOFT_CLIENT_ID", EnvMicrosoftRefreshToken: "secret:MICROSOFT_REFRESH_TOKEN",
		},
		Options: map[string]string{
			OptionUmaAdapter: UmaAdapterMicrosoftMail, OptionTeamsTenantID: "contoso.example.com",
			"default_action": "triage", "reply": "text", OptionAllowedSenders: "*@example.org",
		},
	}
}

func TestValidateServiceConfig_UmaMailServicesAreValidWithoutAReceiveOption(t *testing.T) {
	for name, svc := range map[string]*ServiceConfig{
		"imap.mail": umaIMAPMailService(), "smtp.mail": umaSMTPMailService(),
		"google.mail": umaGoogleMailService(), "microsoft.mail": umaMicrosoftMailService(),
	} {
		t.Run(name, func(t *testing.T) {
			result := ValidateServiceConfig(svc)
			assert.True(t, result.Valid, "issues: %v", result.Issues)
			assert.Empty(t, result.Warnings, "an unset receive mode of a receiver-only adapter is not a warning")
			assert.True(t, UmaReceiverService(svc), "aps serve runs a receiver for it")
			spec, ok := UmaAdapterSpecForService(svc)
			require.True(t, ok)
			assert.Equal(t, "email", spec.PlatformFor(svc.Options))
			assert.False(t, spec.ReceiveOnly, "replies are sent")
		})
	}
}

func TestValidateServiceConfig_UmaMailReceiveModes(t *testing.T) {
	for name, tc := range map[string]struct {
		svc  *ServiceConfig
		mode string
	}{
		"imap":      {umaIMAPMailService(), UmaReceiveMailbox},
		"google":    {umaGoogleMailService(), UmaReceiveMailbox},
		"microsoft": {umaMicrosoftMailService(), UmaReceiveMailbox},
		"smtp":      {umaSMTPMailService(), UmaReceiveListener},
	} {
		t.Run(name, func(t *testing.T) {
			spec, _ := UmaAdapterSpecForService(tc.svc)
			mode, ok := spec.ReceiveModeFor(tc.svc.Options)
			require.True(t, ok)
			assert.Equal(t, tc.mode, mode.Name)
			assert.True(t, mode.Receiver)

			tc.svc.Options["receive"] = tc.mode
			assert.True(t, ValidateServiceConfig(tc.svc).Valid)
			tc.svc.Options["receive"] = "webhook"
			result := ValidateServiceConfig(tc.svc)
			assert.False(t, result.Valid, "there is no webhook to receive at")
			assert.Contains(t, issuesText(result), "receive mode must be one of "+tc.mode)
		})
	}
}

func issuesText(r ServiceValidationResult) string { return strings.Join(r.Issues, "\n") }

func TestValidateServiceConfig_UmaMailboxAdapterIssues(t *testing.T) {
	type tc struct {
		name   string
		svc    func() *ServiceConfig
		mutate func(*ServiceConfig)
		want   string
	}
	set := func(k, v string) func(*ServiceConfig) {
		return func(s *ServiceConfig) { s.Options[k] = v }
	}
	unset := func(k string) func(*ServiceConfig) {
		return func(s *ServiceConfig) { delete(s.Options, k) }
	}
	unbind := func(k string) func(*ServiceConfig) {
		return func(s *ServiceConfig) { delete(s.Env, k) }
	}
	imap, smtp, google, microsoft := umaIMAPMailService, umaSMTPMailService, umaGoogleMailService, umaMicrosoftMailService
	tests := []tc{
		{"imap address required", imap, unset(OptionMailAddress), OptionMailAddress},
		{"imap address bare", imap, set(OptionMailAddress, "Support <support@example.com>"), "bare address"},
		{"imap host required", imap, unset(OptionIMAPHost), OptionIMAPHost},
		{"imap submission host required", imap, unset(OptionSMTPHost), OptionSMTPHost},
		{"imap security", imap, set(OptionIMAPSecurity, "ssl"), OptionIMAPSecurity},
		{"imap port", imap, set(OptionIMAPPort, "70000"), OptionIMAPPort},
		{"imap submission port", imap, set(OptionSMTPPort, "x"), OptionSMTPPort},
		{"imap no credential", imap, func(s *ServiceConfig) { s.Env = map[string]string{} }, "needs a password"},
		{"imap password needs user", imap, unbind(EnvIMAPUsername), "missing env binding " + EnvIMAPUsername},
		{"imap password needs secret", imap, func(s *ServiceConfig) {
			delete(s.Env, EnvIMAPPassword)
			s.Env[EnvIMAPUsername] = "u"
			s.Env[EnvIMAPClientCert] = "c"
		}, "missing env binding " + EnvIMAPClientKey},
		{"imap two kinds", imap, func(s *ServiceConfig) { s.Env[EnvIMAPClientCert] = "c"; s.Env[EnvIMAPClientKey] = "k" }, "one credential kind"},
		{"imap oauth needs provider", imap, func(s *ServiceConfig) {
			s.Env = map[string]string{EnvIMAPUsername: "u", EnvIMAPOAuthClientID: "c", EnvIMAPOAuthRefreshToken: "r"}
		}, OptionOAuthProvider},
		{"imap oauth needs refresh token", imap, func(s *ServiceConfig) {
			s.Env = map[string]string{EnvIMAPUsername: "u", EnvIMAPOAuthClientID: "c"}
			s.Options[OptionOAuthProvider] = MailOAuthGoogle
		}, "missing env binding " + EnvIMAPOAuthRefreshToken},
		{"imap oauth microsoft needs tenant", imap, func(s *ServiceConfig) {
			s.Env = map[string]string{EnvIMAPUsername: "u", EnvIMAPOAuthClientID: "c", EnvIMAPOAuthRefreshToken: "r"}
			s.Options[OptionOAuthProvider] = MailOAuthMicrosoft
		}, OptionTeamsTenantID},

		{"smtp listen required", smtp, unset(OptionSMTPListen), OptionSMTPListen},
		{"smtp listen host:port", smtp, set(OptionSMTPListen, "127.0.0.1"), "host:port"},
		{"smtp listen port", smtp, set(OptionSMTPListen, "127.0.0.1:99999"), "port number"},
		{"smtp recipients required", smtp, unset(OptionRecipients), OptionRecipients},
		{"smtp recipient bare", smtp, set(OptionRecipients, "Support <support@example.com>"), "not a bare address"},
		{"smtp recipient twice", smtp, set(OptionRecipients, "a@example.com,a@EXAMPLE.com"), "listed twice"},
		{"smtp address required", smtp, unset(OptionMailAddress), OptionMailAddress},
		{"smtp hostname", smtp, set(OptionMailHostname, "not a host"), OptionMailHostname},
		{"smtp relay host required", smtp, unset(OptionRelayHost), OptionRelayHost},
		{"smtp relay security", smtp, set(OptionRelaySecurity, "none"), OptionRelaySecurity},
		{"smtp relay credential", smtp, unbind(EnvSMTPPassword), "missing env binding " + EnvSMTPPassword},
		{"smtp insecure_remote boolean", smtp, set(OptionInsecureRemote, "maybe"), OptionInsecureRemote},

		{"google refresh token", google, unbind(EnvGoogleRefreshToken), "missing env binding " + EnvGoogleRefreshToken},
		{"google client id", google, unbind(EnvGoogleClientID), "missing env binding " + EnvGoogleClientID},
		{"google address bare", google, set(OptionMailAddress, "not an address"), OptionMailAddress},

		{"microsoft tenant required", microsoft, unset(OptionTeamsTenantID), OptionTeamsTenantID},
		{"microsoft tenant shape", microsoft, set(OptionTeamsTenantID, "a/b"), OptionTeamsTenantID},
		{"microsoft refresh token", microsoft, unbind(EnvMicrosoftRefreshToken), "missing env binding " + EnvMicrosoftRefreshToken},
		{"microsoft client id", microsoft, unbind(EnvMicrosoftClientID), "missing env binding " + EnvMicrosoftClientID},
		{"microsoft mailbox shape", microsoft, set(OptionMailMailbox, "a b"), OptionMailMailbox},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := tc.svc()
			tc.mutate(svc)
			result := ValidateServiceConfig(svc)
			assert.False(t, result.Valid)
			assert.Contains(t, issuesText(result), tc.want)
		})
	}
}

func TestValidateServiceConfig_UmaMailboxCredentialKinds(t *testing.T) {
	t.Run("imap client certificate", func(t *testing.T) {
		svc := umaIMAPMailService()
		svc.Env = map[string]string{EnvIMAPClientCert: "c", EnvIMAPClientKey: "k"}
		assert.True(t, ValidateServiceConfig(svc).Valid)
	})
	t.Run("imap oauth at google and at microsoft", func(t *testing.T) {
		svc := umaIMAPMailService()
		svc.Env = map[string]string{EnvIMAPUsername: "u", EnvIMAPOAuthClientID: "c", EnvIMAPOAuthRefreshToken: "r"}
		svc.Options[OptionOAuthProvider] = MailOAuthGoogle
		assert.True(t, ValidateServiceConfig(svc).Valid)
		svc.Options[OptionOAuthProvider] = MailOAuthMicrosoft
		svc.Options[OptionTeamsTenantID] = "common"
		assert.True(t, ValidateServiceConfig(svc).Valid)
	})
	t.Run("smtp relay client certificate and oauth", func(t *testing.T) {
		svc := umaSMTPMailService()
		svc.Env = map[string]string{EnvSMTPClientCert: "c", EnvSMTPClientKey: "k"}
		assert.True(t, ValidateServiceConfig(svc).Valid)
		svc.Env = map[string]string{EnvSMTPUsername: "u", EnvSMTPOAuthClientID: "c", EnvSMTPOAuthRefreshToken: "r"}
		svc.Options[OptionOAuthProvider] = MailOAuthGoogle
		assert.True(t, ValidateServiceConfig(svc).Valid)
	})
}

func TestValidateServiceConfig_UmaSMTPListenIsLoopbackOnlyUnlessInsecureRemote(t *testing.T) {
	refused := []string{"0.0.0.0:25", ":25", "[::]:25", "192.0.2.10:25", "mail.example.com:25", "10.0.0.5:2525", "[2001:db8::1]:25", "localhost.example.com:25"}
	for _, listen := range refused {
		t.Run("refused "+listen, func(t *testing.T) {
			svc := umaSMTPMailService()
			svc.Options[OptionSMTPListen] = listen
			result := ValidateServiceConfig(svc)
			assert.False(t, result.Valid)
			assert.Contains(t, issuesText(result), OptionInsecureRemote)
			assert.Empty(t, result.Warnings)

			svc.Options[OptionInsecureRemote] = "false"
			assert.False(t, ValidateServiceConfig(svc).Valid, "false is not consent")

			svc.Options[OptionInsecureRemote] = "true"
			result = ValidateServiceConfig(svc)
			assert.True(t, result.Valid, "issues: %v", result.Issues)
			require.NotEmpty(t, result.Warnings)
			assert.Contains(t, strings.Join(result.Warnings, "\n"), "unauthenticated, unencrypted")
		})
	}
	for _, listen := range []string{"127.0.0.1:25", "127.0.0.2:2525", "[::1]:25", "localhost:2525", "LOCALHOST:2525"} {
		t.Run("loopback "+listen, func(t *testing.T) {
			svc := umaSMTPMailService()
			svc.Options[OptionSMTPListen] = listen
			result := ValidateServiceConfig(svc)
			assert.True(t, result.Valid, "issues: %v", result.Issues)
			assert.Empty(t, result.Warnings)
			svc.Options[OptionInsecureRemote] = "true"
			assert.Empty(t, ValidateServiceConfig(svc).Warnings, "loopback needs no warning even with the flag")
		})
	}
}

func TestUmaListenAddress(t *testing.T) {
	addr, loopback, err := UmaListenAddress(map[string]string{OptionSMTPListen: " 127.0.0.1:2525 "})
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:2525", addr)
	assert.True(t, loopback)
	_, _, err = UmaListenAddress(map[string]string{})
	require.Error(t, err)
	_, loopback, err = UmaListenAddress(map[string]string{OptionSMTPListen: "[fe80::1%lo0]:25"})
	require.NoError(t, err)
	assert.False(t, loopback, "a link-local address is not loopback")
	_, loopback, err = UmaListenAddress(map[string]string{OptionSMTPListen: "[::1%lo0]:25"})
	require.NoError(t, err)
	assert.True(t, loopback)
}

func TestValidateServiceConfig_UmaMailWarnsWithoutAllowedSenders(t *testing.T) {
	for name, svc := range map[string]*ServiceConfig{
		"imap": umaIMAPMailService(), "smtp": umaSMTPMailService(), "google": umaGoogleMailService(), "microsoft": umaMicrosoftMailService(),
	} {
		t.Run(name, func(t *testing.T) {
			delete(svc.Options, OptionAllowedSenders)
			result := ValidateServiceConfig(svc)
			assert.True(t, result.Valid)
			assert.Contains(t, strings.Join(result.Warnings, "\n"), "no allowed senders")
		})
	}
}

func TestUmaIgnoredOptions_MailAdaptersReadTheirOptions(t *testing.T) {
	smtp := umaSMTPMailService()
	assert.Empty(t, UmaIgnoredOptions(smtp), "smtp.mail reads recipients")
	microsoft := umaMicrosoftMailService()
	assert.Empty(t, UmaIgnoredOptions(microsoft), "microsoft.mail reads tenant_id")
	imap := umaIMAPMailService()
	imap.Options[OptionOAuthProvider] = MailOAuthMicrosoft
	imap.Options[OptionTeamsTenantID] = "common"
	assert.Empty(t, UmaIgnoredOptions(imap), "imap.mail reads tenant_id for OAuth2 at Microsoft")

	twilio := umaTwilioSMSService()
	twilio.Options[OptionRecipients] = "a@example.com"
	twilio.Options[OptionTeamsTenantID] = "common"
	ignored := UmaIgnoredOptions(twilio)
	got := make([]string, 0, len(ignored))
	for _, o := range ignored {
		got = append(got, o.Option)
	}
	assert.ElementsMatch(t, []string{OptionRecipients, OptionTeamsTenantID}, got, "the other adapters still ignore them")
}

func TestUmaMailHostname(t *testing.T) {
	assert.Equal(t, "mx.example.com", UmaMailHostname(map[string]string{OptionMailHostname: " mx.example.com "}))
	assert.Equal(t, "example.com", UmaMailHostname(map[string]string{OptionMailAddress: "support@Example.COM"}))
	assert.Empty(t, UmaMailHostname(map[string]string{}))
}

func TestDescribeServiceRuntime_UmaMailReceivers(t *testing.T) {
	info := describeUmaServiceRuntime(umaSMTPMailService())
	assert.Contains(t, info.Receives, "receiver started by `aps serve`")
	assert.Contains(t, info.Receives, UmaReceiveListener)
	assert.Empty(t, info.Routes)
	assert.Equal(t, UmaReceiveListener, info.Metadata.ReceiveMode)
	info = describeUmaServiceRuntime(umaIMAPMailService())
	assert.Equal(t, UmaReceiveMailbox, info.Metadata.ReceiveMode)
	assert.Contains(t, info.Replies, "imap.mail", "replies are sent")
	assert.NotContains(t, info.Replies, "disabled")
}
