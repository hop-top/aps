package service

import (
	"fmt"
	"io"

	"hop.top/aps/internal/core"
)

// printStartReceive reports how the service takes its events: the webhook URL
// a provider calls, or, for a service a receiver reads, the receive mode
// (polling, gateway, mailbox, listener) it runs under `aps serve`. `service
// start` runs no receiver either way.
func printStartReceive(out io.Writer, service *core.ServiceConfig, baseURL string) error {
	if core.UmaReceiverService(service) {
		mode := core.UmaReceiveModeOf(service)
		if core.UmaServesWebhook(service) {
			webhookURL, err := core.ServiceWebhookURL(service, baseURL)
			if err != nil {
				return fmt.Errorf("service webhook url: %w", err)
			}
			_, _ = fmt.Fprintf(out, "receives: %s, under `aps serve`, and provider push at the webhook; this command starts no receiver\n", mode)
			_, _ = fmt.Fprintf(out, "webhook_url: %s\n", webhookURL)
			return nil
		}
		_, _ = fmt.Fprintf(out, "receives: %s, under `aps serve`; this command starts no receiver and the service has no webhook\n", mode)
		return nil
	}
	webhookURL, err := core.ServiceWebhookURL(service, baseURL)
	if err != nil {
		return fmt.Errorf("service webhook url: %w", err)
	}
	_, _ = fmt.Fprintf(out, "webhook_url: %s\n", webhookURL)
	return nil
}
