package umabridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
)

// pollBotAPI stands in for api.telegram.org for a bot that is read by long
// polling: getUpdates hands out the queued updates once and then answers
// empty; sendMessage is recorded. With conflict set, getUpdates is refused
// as Telegram refuses a second reader.
type pollBotAPI struct {
	fakeBotAPI

	pmu      sync.Mutex
	queued   []json.RawMessage
	polls    int
	conflict bool
}

func (f *pollBotAPI) queue(update []byte) {
	f.pmu.Lock()
	defer f.pmu.Unlock()
	f.queued = append(f.queued, update)
}

func (f *pollBotAPI) Do(r *http.Request) (*http.Response, error) {
	if !strings.HasSuffix(r.URL.Path, "/getUpdates") {
		return f.fakeBotAPI.Do(r)
	}
	f.pmu.Lock()
	f.polls++
	updates := f.queued
	f.queued = nil
	conflict := f.conflict
	f.pmu.Unlock()
	reply := func(status int, body string) (*http.Response, error) {
		return &http.Response{
			StatusCode: status, Request: r,
			Header: http.Header{"Content-Type": {"application/json"}},
			Body:   io.NopCloser(strings.NewReader(body)),
		}, nil
	}
	if conflict {
		return reply(http.StatusConflict, `{"ok":false,"error_code":409,"description":"Conflict: terminated by other getUpdates request"}`)
	}
	if len(updates) == 0 {
		// A long poll with nothing to say lasts until the caller gives up.
		select {
		case <-r.Context().Done():
			return nil, fmt.Errorf("poll: %w", r.Context().Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	raw, _ := json.Marshal(updates)
	return reply(http.StatusOK, `{"ok":true,"result":`+string(raw)+`}`)
}

// tgPollService is a telegram.messages service that reads its bot by long
// polling: it binds the bot token only, no webhook secret.
func tgPollService() *core.ServiceConfig {
	svc := tgService()
	svc.Options["receive"] = core.UmaReceivePolling
	delete(svc.Env, core.EnvTelegramWebhookSecret)
	return svc
}

type tgPollHarness struct {
	*harness
	api *pollBotAPI
}

func newTelegramPollHarness(t *testing.T, svc *core.ServiceConfig, fn func(msgtypes.ExecutionHandoff) (*msgtypes.ExecutionResult, error)) *tgPollHarness {
	t.Helper()
	api := &pollBotAPI{}
	h := newHarnessWith(t, svc, fn, func(c *Config) {
		c.Store = tgStore
		c.HTTP = api
	})
	return &tgPollHarness{harness: h, api: api}
}

// receive runs the bridge's receiver until the returned stop is called and
// reports what Receive returned.
func (h *tgPollHarness) receive(t *testing.T) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- h.bridge.Receive(ctx) }()
	return func() error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			t.Error("receiver did not stop")
			return nil
		}
	}
}

func TestTelegramPollUpdateRunsActionAndRepliesInTheChat(t *testing.T) {
	h := newTelegramPollHarness(t, tgPollService(), replyWith("polled back"))
	require.True(t, h.bridge.Receives())
	stop := h.receive(t)
	h.api.queue(tgMessage(1, 10, tgChat, "private", tgUser, "hi by poll", nil))

	waitFor(t, "sendMessage", func() bool { return len(h.api.sent()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "telegram", msg.Platform)
	assert.Equal(t, "1100", msg.Sender.ID)
	assert.Equal(t, "hi by poll", msg.Text)
	call := h.api.sent()[0]
	assert.Equal(t, "/bot"+tgBotToken+"/sendMessage", call.Path)
	assert.EqualValues(t, tgChat, call.Body["chat_id"])
	assert.Equal(t, "polled back", call.Body["text"])
	assert.ErrorIs(t, stop(), context.Canceled, "the receiver ends with the context that stopped it")
}

func TestTelegramPollServiceRefusesWebhookRequests(t *testing.T) {
	h := newTelegramPollHarness(t, tgPollService(), replyWith("never"))
	raw := tgMessage(1, 10, tgChat, "private", tgUser, "forged", nil)
	for _, secret := range []*string{nil, ptr("not-the-secret-0123456789"), ptr(tgSecret)} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", bytes.NewReader(raw))
		if secret != nil {
			req.Header.Set(tgHeader, *secret)
		}
		h.bridge.Webhook().ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code)
	}
	assert.Empty(t, h.exec.calls(), "no request reaches the action")
	assert.Empty(t, h.api.sent())
}

func ptr(s string) *string { return &s }

func TestTelegramWebhookServiceDoesNotReceive(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("ok"))
	assert.False(t, h.bridge.Receives())
	assert.Error(t, h.bridge.Receive(t.Context()), "a webhook service has no receiver to run")
}

func TestTelegramPollConflictEndsTheReceiverAsAConflict(t *testing.T) {
	h := newTelegramPollHarness(t, tgPollService(), replyWith("never"))
	h.api.conflict = true
	err := h.bridge.Receive(t.Context())
	require.Error(t, err)
	class, reason := ErrorSummary(err)
	assert.Equal(t, "conflict", class)
	assert.NotEmpty(t, reason)
	assert.NotContains(t, err.Error(), tgBotToken)
	assert.NotContains(t, reason, tgBotToken)
}

func TestTelegramPollWithoutTheWebhookSecretStarts(t *testing.T) {
	svc := tgPollService()
	_, err := New(t.Context(), Config{
		Service: svc, Router: stubRouter{}, Executor: &stubExecutor{fn: replyWith("x")},
		Store: func(name string) (string, bool) {
			if name == "TG_SECRET" {
				return "", false
			}
			return tgStore(name)
		},
		HTTP: &pollBotAPI{}, Host: &core.UmaHostConfig{},
	})
	require.NoError(t, err)

	// The webhook mode still needs it.
	hook := tgService()
	_, err = New(t.Context(), Config{
		Service: hook, Router: stubRouter{}, Executor: &stubExecutor{fn: replyWith("x")},
		Store: func(name string) (string, bool) {
			if name == "TG_SECRET" {
				return "", false
			}
			return tgStore(name)
		},
		HTTP: &fakeBotAPI{}, Host: &core.UmaHostConfig{},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), core.EnvTelegramWebhookSecret)
}

func TestTelegramPollingRunsCommandsAndCallbackQueries(t *testing.T) {
	h := newTelegramPollHarness(t, tgPollService(), replyWith("ok"))
	stop := h.receive(t)
	h.api.queue(tgCommand(1, 90, tgChat, "private", tgUser, "/start by-poll", nil))
	h.api.queue(tgPress(2, "cb1", tgUser, "approve:42", tgChat, "private", 91, 0))

	waitFor(t, "both actions", func() bool { return len(h.exec.calls()) == 2 })
	kinds := map[string]string{}
	for _, c := range h.exec.calls() {
		kinds[fmt.Sprint(c.Message.PlatformMetadata["telegram_update_kind"])] = c.Message.Text
	}
	assert.Equal(t, map[string]string{"command": "/start by-poll", "callback_query": "approve:42"}, kinds)
	waitFor(t, "callback answered", func() bool {
		for _, c := range h.api.sent() {
			if strings.HasSuffix(c.Path, "/answerCallbackQuery") {
				return true
			}
		}
		return false
	})
	assert.ErrorIs(t, stop(), context.Canceled)
}

func TestIngressModeFollowsTheReceiveMode(t *testing.T) {
	poll := newTelegramPollHarness(t, tgPollService(), replyWith("ok"))
	hook := newTelegramHarness(t, tgService(), replyWith("ok"))
	assert.Equal(t, msgtypes.IngressModePolling, poll.bridge.ingressMode())
	assert.Equal(t, msgtypes.IngressModeWebhook, hook.bridge.ingressMode())
	assert.Equal(t, []msgtypes.IngressMode{msgtypes.IngressModePolling}, (&provider{ingress: poll.bridge.ingressMode()}).Metadata().IngressModes)
}
