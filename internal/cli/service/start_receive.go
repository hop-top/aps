package service

import (
	"fmt"
	"io"

	"hop.top/aps/internal/core"
)

// startReceiveInfo reports how the service takes its events: the webhook URL
// a provider calls, or, for a service a receiver reads, the receive mode
// (polling, gateway, mailbox, listener) it runs under `aps serve`. `service
// start` runs no receiver either way. receives is empty when the service
// only has a webhook; webhookURL is empty when it has none.
func startReceiveInfo(service *core.ServiceConfig, baseURL string) (receives, webhookURL string, err error) {
	if core.UmaReceiverService(service) {
		mode := core.UmaReceiveModeOf(service)
		if core.UmaServesWebhook(service) {
			webhookURL, err := core.ServiceWebhookURL(service, baseURL)
			if err != nil {
				return "", "", fmt.Errorf("service webhook url: %w", err)
			}
			return fmt.Sprintf("%s, under `aps serve`, and provider push at the webhook; this command starts no receiver", mode), webhookURL, nil
		}
		return fmt.Sprintf("%s, under `aps serve`; this command starts no receiver and the service has no webhook", mode), "", nil
	}
	webhookURL, err = core.ServiceWebhookURL(service, baseURL)
	if err != nil {
		return "", "", fmt.Errorf("service webhook url: %w", err)
	}
	return "", webhookURL, nil
}

// printStartReceive writes the startReceiveInfo lines.
func printStartReceive(out io.Writer, service *core.ServiceConfig, baseURL string) error {
	receives, webhookURL, err := startReceiveInfo(service, baseURL)
	if err != nil {
		return err
	}
	if receives != "" {
		_, _ = fmt.Fprintf(out, "receives: %s\n", receives)
	}
	if webhookURL != "" {
		_, _ = fmt.Fprintf(out, "webhook_url: %s\n", webhookURL)
	}
	return nil
}
