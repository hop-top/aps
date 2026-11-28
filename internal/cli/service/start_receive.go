package service

import (
	"fmt"
	"io"

	"hop.top/aps/internal/core"
)

// printStartReceive reports how the service takes its events: the webhook URL
// a provider calls, or, for a service a receiver reads, that it receives by
// polling under `aps serve`. `service start` runs no receiver either way.
func printStartReceive(out io.Writer, service *core.ServiceConfig, baseURL string) error {
	if core.UmaReceiverService(service) {
		_, _ = fmt.Fprintln(out, "receives: polling, under `aps serve`; this command starts no receiver and the service has no webhook")
		return nil
	}
	webhookURL, err := core.ServiceWebhookURL(service, baseURL)
	if err != nil {
		return fmt.Errorf("service webhook url: %w", err)
	}
	_, _ = fmt.Fprintf(out, "webhook_url: %s\n", webhookURL)
	return nil
}
