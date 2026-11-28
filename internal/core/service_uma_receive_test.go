package core

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func umaTelegramPollingService() *ServiceConfig {
	svc := umaTelegramService()
	svc.Options["receive"] = UmaReceivePolling
	delete(svc.Env, EnvTelegramWebhookSecret)
	return svc
}

func TestUmaTelegramPoll_ValidatesWithoutTheWebhookSecret(t *testing.T) {
	result := ValidateServiceConfig(umaTelegramPollingService())
	assert.True(t, result.Valid, "issues: %v", result.Issues)
	assert.Empty(t, result.Issues)
	assert.True(t, UmaReceiverService(umaTelegramPollingService()))
}

func TestUmaTelegramWebhookStillNeedsTheSecret(t *testing.T) {
	svc := umaTelegramService()
	delete(svc.Env, EnvTelegramWebhookSecret)
	result := ValidateServiceConfig(svc)
	assert.False(t, result.Valid)
	assert.Contains(t, joinIssues(result.Issues), "missing env binding "+EnvTelegramWebhookSecret)
	assert.False(t, UmaReceiverService(umaTelegramService()), "webhook mode starts no receiver")

	unset := umaTelegramService()
	delete(unset.Options, "receive")
	assert.False(t, UmaReceiverService(unset), "the default is webhook")
}

func TestUmaReceiveModeNamesTheAllowedOnes(t *testing.T) {
	for _, value := range []string{"bogus", "poll", "interaction"} {
		svc := umaTelegramPollingService()
		svc.Options["receive"] = value
		result := ValidateServiceConfig(svc)
		assert.False(t, result.Valid, value)
		assert.Contains(t, joinIssues(result.Issues), "receive mode must be one of webhook, polling", value)
	}
}

func TestUmaReceiveModeOfAdaptersWithoutReceiversIsUnchanged(t *testing.T) {
	svc := umaTwilioSMSService()
	svc.Options["receive"] = "poll"
	result := ValidateServiceConfig(svc)
	assert.False(t, result.Valid)
	assert.Contains(t, joinIssues(result.Issues), "message receive mode must be webhook or polling")
	svc.Options["receive"] = UmaReceivePolling
	assert.False(t, UmaReceiverService(svc), "no receiver exists for it")

	svc.Options["receive"] = "webhook"
	assert.True(t, ValidateServiceConfig(svc).Valid)
}

func TestUmaReceiveModePollingIsNotAnIgnoredOptionOfTelegram(t *testing.T) {
	for _, hit := range UmaIgnoredOptions(umaTelegramPollingService()) {
		assert.NotEqual(t, "receive", hit.Option)
	}
	svc := umaTwilioSMSService()
	svc.Options["receive"] = UmaReceivePolling
	hits := UmaIgnoredOptions(svc)
	ignored := make([]string, 0, len(hits))
	for _, hit := range hits {
		ignored = append(ignored, hit.Option)
	}
	assert.Contains(t, ignored, "receive", "an adapter without a receiver still ignores it")
}

func TestUmaReceiverServiceDescribesNoWebhookRoute(t *testing.T) {
	info := DescribeServiceRuntime(umaTelegramPollingService())
	assert.Contains(t, info.Receives, "aps serve")
	assert.Contains(t, info.Receives, "refuses")
	assert.Empty(t, info.Routes)
	assert.Equal(t, "polling", info.Metadata.ReceiveMode)

	hook := DescribeServiceRuntime(umaTelegramService())
	assert.Equal(t, "webhook", hook.Metadata.ReceiveMode)
	assert.NotEmpty(t, hook.Routes)
}

func TestListServicesLoadsEverySavedServiceAndReportsTheBrokenOne(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("APS_DATA_PATH", "")
	services, err := ListServices()
	require.NoError(t, err)
	assert.Empty(t, services, "no services directory yet")

	require.NoError(t, SaveService(umaTelegramPollingService()))
	sms := umaTwilioSMSService()
	require.NoError(t, SaveService(sms))
	dir, err := GetServicesDir()
	require.NoError(t, err)
	require.NoError(t, osWriteFile(dir+"/broken.yaml", "id: [unclosed"))

	services, err = ListServices()
	require.Error(t, err, "the broken file is reported")
	ids := make([]string, 0, len(services))
	for _, s := range services {
		ids = append(ids, s.ID)
	}
	assert.ElementsMatch(t, []string{"tg-uma", "sms-uma"}, ids, "the others still load")
}

func osWriteFile(path, content string) error { return os.WriteFile(path, []byte(content), 0o600) }
