package core

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pushGoogleService() *ServiceConfig {
	svc := umaGoogleMailService()
	svc.Options[OptionMailTopic] = "projects/aps-test/topics/gmail"
	svc.Options[OptionMailPushAudience] = "https://aps.example.com/services/mail-gmail/webhook"
	svc.Options[OptionMailPushServiceAccount] = "push@aps-test.iam.gserviceaccount.com"
	return svc
}

func pushMicrosoftService() *ServiceConfig {
	svc := umaMicrosoftMailService()
	svc.Options[OptionMailNotificationURL] = "https://aps.example.com/services/mail-graph/webhook"
	svc.Env[EnvMicrosoftNotificationSecret] = "secret:GRAPH_NOTIFICATION_SECRET"
	return svc
}

func TestMailPollIntervalBounds(t *testing.T) {
	cases := []struct {
		value string
		want  time.Duration
		ok    bool
	}{
		{"", 0, true},
		{"29999", 0, false},
		{"30000", 30 * time.Second, true},
		{"300000", 5 * time.Minute, true},
		{"3600000", time.Hour, true},
		{"3600001", 0, false},
		{"0", 0, false},
		{"-30000", 0, false},
		{"5m", 0, false},
		{"abc", 0, false},
		{"1.5", 0, false},
	}
	for _, c := range cases {
		t.Run("value "+c.value, func(t *testing.T) {
			got, err := MailPollInterval(map[string]string{OptionMailPollIntervalMS: c.value})
			if !c.ok {
				require.Error(t, err)
				assert.Contains(t, err.Error(), OptionMailPollIntervalMS)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

func TestValidateServiceConfig_UmaMailPollInterval(t *testing.T) {
	for name, build := range map[string]func() *ServiceConfig{"google.mail": umaGoogleMailService, "microsoft.mail": umaMicrosoftMailService} {
		t.Run(name, func(t *testing.T) {
			for _, bad := range []string{"29999", "3600001", "5m", "-1"} {
				svc := build()
				svc.Options[OptionMailPollIntervalMS] = bad
				result := ValidateServiceConfig(svc)
				assert.False(t, result.Valid, bad)
				assert.Contains(t, strings.Join(result.Issues, "\n"), OptionMailPollIntervalMS, bad)
			}
			for _, good := range []string{"30000", "3600000"} {
				svc := build()
				svc.Options[OptionMailPollIntervalMS] = good
				result := ValidateServiceConfig(svc)
				assert.True(t, result.Valid, "%s: %v", good, result.Issues)
			}
		})
	}
}

func TestValidateServiceConfig_GmailPush(t *testing.T) {
	result := ValidateServiceConfig(pushGoogleService())
	require.True(t, result.Valid, result.Issues)

	cases := map[string]func(*ServiceConfig){
		"topic without audience":        func(s *ServiceConfig) { delete(s.Options, OptionMailPushAudience) },
		"topic without service account": func(s *ServiceConfig) { delete(s.Options, OptionMailPushServiceAccount) },
		"service account not an email":  func(s *ServiceConfig) { s.Options[OptionMailPushServiceAccount] = "push" },
		"malformed topic":               func(s *ServiceConfig) { s.Options[OptionMailTopic] = "gmail" },
		"audience with a space":         func(s *ServiceConfig) { s.Options[OptionMailPushAudience] = "https://aps.example.com/a b" },
		"audience without topic": func(s *ServiceConfig) {
			delete(s.Options, OptionMailTopic)
		},
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			svc := pushGoogleService()
			edit(svc)
			result := ValidateServiceConfig(svc)
			assert.False(t, result.Valid, "%v", result.Issues)
		})
	}
}

func TestValidateServiceConfig_GraphPush(t *testing.T) {
	result := ValidateServiceConfig(pushMicrosoftService())
	require.True(t, result.Valid, result.Issues)

	cases := map[string]func(*ServiceConfig){
		"http url": func(s *ServiceConfig) {
			s.Options[OptionMailNotificationURL] = "http://aps.example.com/services/mail-graph/webhook"
		},
		"url with a query":  func(s *ServiceConfig) { s.Options[OptionMailNotificationURL] += "?x=1" },
		"url with userinfo": func(s *ServiceConfig) { s.Options[OptionMailNotificationURL] = "https://u:p@aps.example.com/x" },
		"relative url":      func(s *ServiceConfig) { s.Options[OptionMailNotificationURL] = "/services/mail-graph/webhook" },
		"no secret binding": func(s *ServiceConfig) { delete(s.Env, EnvMicrosoftNotificationSecret) },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			svc := pushMicrosoftService()
			edit(svc)
			assert.False(t, ValidateServiceConfig(svc).Valid)
		})
	}

	t.Run("another route is a warning", func(t *testing.T) {
		svc := pushMicrosoftService()
		svc.Options[OptionMailNotificationURL] = "https://aps.example.com/hooks/graph"
		result := ValidateServiceConfig(svc)
		assert.True(t, result.Valid, result.Issues)
		assert.Contains(t, strings.Join(result.Warnings, "\n"), "/services/mail-graph/webhook")
	})
}

func TestUmaServesWebhookOnlyWithPushOn(t *testing.T) {
	assert.False(t, UmaServesWebhook(umaGoogleMailService()), "off by default: the route stays refused")
	assert.True(t, UmaReceiverService(umaGoogleMailService()))
	assert.True(t, UmaServesWebhook(pushGoogleService()))
	assert.True(t, UmaReceiverService(pushGoogleService()), "push comes with the receiver, never instead of it")
	assert.False(t, UmaServesWebhook(umaMicrosoftMailService()))
	assert.True(t, UmaServesWebhook(pushMicrosoftService()))
	assert.False(t, UmaServesWebhook(umaIMAPMailService()))
	assert.False(t, UmaServesWebhook(umaSMTPMailService()))
	assert.False(t, UmaServesWebhook(nil))
}

func TestDescribeServiceRuntime_MailPushKeepsTheRoute(t *testing.T) {
	off := describeUmaServiceRuntime(umaGoogleMailService())
	assert.Empty(t, off.Routes)
	on := describeUmaServiceRuntime(pushGoogleService())
	assert.Equal(t, []string{"/services/mail-gmail/webhook"}, on.Routes)
	assert.Contains(t, on.Receives, "receiver started by `aps serve`")
	assert.Contains(t, on.Receives, "push")
}
