package umabridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/uma"
	"hop.top/uma/model"
)

// receiverOwner names the bridge's Receive call as the holder of the
// channel's receiver lease. The engine's store is in memory, so the lease
// lives and dies with the bridge.
const receiverOwner = "aps-bridge-receiver"

// Receives reports whether the service takes its provider's events through
// a receiver (Receive) instead of a webhook.
func (b *Bridge) Receives() bool { return b.receives }

// ingressMode is how the service's events reach the bridge.
func (b *Bridge) ingressMode() msgtypes.IngressMode {
	if b.receives {
		if b.entry.ingress != "" {
			return b.entry.ingress
		}
		return msgtypes.IngressModePolling
	}
	return msgtypes.IngressModeWebhook
}

// Receive runs the service's receiver through uma until ctx ends or the
// receiver fails for good, which it returns. uma reconnects after a
// retryable failure by its own retry policy; what comes back is final for
// that call (the policy's attempts are spent, or the failure is not
// retryable), and the caller decides whether to start it again. Receive
// holds no state of its own, so a second call after a return is a fresh
// receiver over the same engine.
func (b *Bridge) Receive(ctx context.Context) error {
	if !b.receives {
		return fmt.Errorf("uma bridge: service %q receives by webhook", b.cfg.Service.ID)
	}
	if err := b.engine.Runtime().Receive(ctx, serviceCall, b.channel, uma.ReceiveOwner(receiverOwner)); err != nil {
		return fmt.Errorf("uma bridge: receive: %w", err)
	}
	return nil
}

// refusedWebhook is the webhook of a service that receives without one.
func refusedWebhook() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "this service takes no webhook", http.StatusNotFound)
	})
}

// ErrorSummary describes a receiver failure for a log line without carrying
// anything from the provider's payload: the class is uma's error code and
// the reason uma's own safe message, both empty-safe. An error that is not
// uma's is its own class and has no reason.
func ErrorSummary(err error) (class, reason string) {
	var merr *model.Error
	if errors.As(err, &merr) {
		return string(merr.Code), merr.SafeMessage
	}
	return "error", ""
}
