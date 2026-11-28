package service

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
)

func startTelegramService(mode string) *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: "tg-uma", Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Options: map[string]string{core.OptionUmaAdapter: core.UmaAdapterTelegram, "receive": mode},
	}
}

func TestStartReportsPollingNotAWebhookURL(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, printStartReceive(&out, startTelegramService(core.UmaReceivePolling), "http://127.0.0.1:8080"))
	assert.Contains(t, out.String(), "polling")
	assert.Contains(t, out.String(), "aps serve")
	assert.NotContains(t, out.String(), "webhook_url")
	assert.NotContains(t, out.String(), "/webhook")
}

func TestStartReportsTheWebhookURLOfAWebhookService(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, printStartReceive(&out, startTelegramService("webhook"), "http://127.0.0.1:8080"))
	assert.Contains(t, out.String(), "webhook_url: http://127.0.0.1:8080/services/tg-uma/webhook")
}
