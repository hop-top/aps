package messenger

import (
	"context"
	"fmt"
	"time"

	"hop.top/aps/internal/adapters/umabridge"
	"hop.top/aps/internal/core"
	"hop.top/aps/internal/logging"
	"hop.top/uma/ports"
)

// Backoff between two starts of a failing receiver: it doubles from the
// minimum to the maximum. A start that ran for the maximum before it failed
// was healthy, so the next failure starts the sequence over.
const (
	receiverBackoffMin = time.Second
	receiverBackoffMax = time.Minute
)

// umaSeams are the host-side dependencies tests replace: the provider HTTP
// client, the supervisor's sleep between starts, its clock, the log and the
// shutdown bound. The zero value is production.
type umaSeams struct {
	HTTP  ports.HTTPClient
	Sleep func(ctx context.Context, d time.Duration) error
	Now   func() time.Time
	Log   *logging.Logger
	// StopTimeout bounds how long closing the mounts waits for bridges and
	// receivers; zero is umaStopTimeout.
	StopTimeout time.Duration
}

func (s umaSeams) stopTimeout() time.Duration {
	if s.StopTimeout > 0 {
		return s.StopTimeout
	}
	return umaStopTimeout
}

func (s umaSeams) sleep(ctx context.Context, d time.Duration) error {
	if s.Sleep != nil {
		return s.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("receiver wait: %w", ctx.Err())
	}
}

func (s umaSeams) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s umaSeams) log() *logging.Logger {
	if s.Log != nil {
		return s.Log
	}
	return logging.GetLogger()
}

// backoff is the pause before the next start of a failing receiver.
type backoff struct{ next time.Duration }

func (b *backoff) take() time.Duration {
	if b.next < receiverBackoffMin {
		b.next = receiverBackoffMin
	}
	d := b.next
	b.next = min(b.next*2, receiverBackoffMax)
	return d
}

func (b *backoff) reset() { b.next = 0 }

// startReceivers starts a receiver for every uma service whose receive mode
// has no webhook. It is called by `aps serve` and by nothing else: a bridge
// of a webhook service is still built on its first request, and no command
// that only registers routes starts a receiver. The services are read once,
// here; a service that changes afterwards takes effect at the next start.
// ctx ends every receiver started here, as closing the mounts does.
//
// A receiver that cannot start, or dies, is isolated: it is logged and started
// again under its own backoff, and no other service notices.
func (m *umaMounts) startReceivers(ctx context.Context) {
	services, err := core.ListServices()
	if err != nil {
		// Services that did load are still served.
		m.seams.log().Warn("uma receivers: some services could not be read", "error", err)
	}
	for _, service := range services {
		if !core.UmaReceiverService(service) {
			continue
		}
		if result := core.ValidateServiceConfig(service); !result.Valid {
			m.seams.log().Warn("uma receiver not started: service is invalid", "service", service.ID, "issues", result.Issues)
			continue
		}
		m.mu.Lock()
		_, running := m.receivers[service.ID]
		if m.closed || running {
			m.mu.Unlock()
			continue
		}
		m.receivers[service.ID] = struct{}{}
		m.wg.Add(1)
		m.mu.Unlock()

		runCtx, cancel := context.WithCancel(m.ctx)
		stop := context.AfterFunc(ctx, cancel)
		go func() {
			defer m.wg.Done()
			defer stop()
			defer cancel()
			m.superviseReceiver(runCtx, service)
		}()
	}
}

// superviseReceiver keeps one service's receiver running until ctx ends:
// it builds the bridge (again, when its worker died), and each failure waits
// out the backoff before the next start.
func (m *umaMounts) superviseReceiver(ctx context.Context, service *core.ServiceConfig) {
	var bo backoff
	attempt := 0
	fail := func(class, reason string) bool {
		attempt++
		delay := bo.take()
		fields := []any{"service", service.ID, "class", class, "attempt", attempt, "retry_in", delay.String()}
		if reason != "" {
			fields = append(fields, "reason", reason)
		}
		if class == "conflict" {
			// Telegram answers a second reader of the same bot, or a webhook
			// set for it, with a conflict.
			fields = append(fields, "hint", "another process or a webhook holds this bot; run one serving process per service")
		}
		m.seams.log().Warn("uma receiver failed", fields...)
		return m.seams.sleep(ctx, delay) == nil
	}
	for ctx.Err() == nil {
		bridge, err := m.newBridge(ctx, service)
		if err != nil {
			// The error is the bridge's own text: bindings by name, never
			// by value.
			if !fail("start", err.Error()) {
				return
			}
			continue
		}
		if core.UmaServesWebhook(service) {
			// The webhook route answers through this bridge's engine, whose
			// receiver a push notification wakes.
			m.setPushHook(service.ID, bridge.Webhook())
		}
		again := m.runReceiver(ctx, service, bridge, &bo, fail)
		m.setPushHook(service.ID, nil)
		if !again {
			return
		}
	}
}

// newBridge builds the bridge of a receiving service.
func (m *umaMounts) newBridge(ctx context.Context, service *core.ServiceConfig) (*umabridge.Bridge, error) {
	return m.build(ctx, service, core.LoadUmaHostConfig())
}

// runReceiver runs one built bridge: its worker, and its receiver again after
// each failure. It returns true when the bridge's worker stopped and a new
// bridge should be built, false when ctx ended.
func (m *umaMounts) runReceiver(ctx context.Context, service *core.ServiceConfig, bridge *umabridge.Bridge, bo *backoff, fail func(class, reason string) bool) bool {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	workerDone := make(chan error, 1)
	go func() { workerDone <- bridge.Run(runCtx) }()
	receiverDone := make(chan struct{})
	go func() {
		defer close(receiverDone)
		for runCtx.Err() == nil {
			started := m.seams.now()
			err := bridge.Receive(runCtx)
			if runCtx.Err() != nil {
				return
			}
			if m.seams.now().Sub(started) >= receiverBackoffMax {
				bo.reset()
			}
			class, reason := "ended", ""
			if err != nil {
				class, reason = umabridge.ErrorSummary(err)
			}
			if !fail(class, reason) {
				return
			}
		}
	}()

	var workerErr error
	select {
	case workerErr = <-workerDone:
	case <-ctx.Done():
		workerErr = <-workerDone
	}
	cancel()
	<-receiverDone
	closeCtx, closeCancel := context.WithTimeout(context.WithoutCancel(ctx), umaStopTimeout)
	defer closeCancel()
	if err := bridge.Close(closeCtx); err != nil {
		m.seams.log().Warn("uma receiver bridge close", "service", service.ID, "error", err.Error())
	}
	if ctx.Err() != nil {
		return false
	}
	class, reason := "worker", ""
	if workerErr != nil {
		_, reason = umabridge.ErrorSummary(workerErr)
	}
	return fail(class, reason)
}
