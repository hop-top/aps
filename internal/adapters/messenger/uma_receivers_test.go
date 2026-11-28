package messenger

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
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
	"hop.top/aps/internal/logging"
)

const (
	rxOKToken   = "7000001:AAfixtureOkTokenNotReal"  // #nosec G101 -- fixture value
	rxBadToken  = "7000002:AAfixtureBadTokenNotReal" // #nosec G101 -- fixture value
	rxSecret    = "hook-secret_0123456789-abcdef"    // #nosec G101 -- fixture value
	rxUser      = int64(1100)
	rxStopSlack = 5 * time.Second
)

// tgBots stands in for api.telegram.org for several bots, told apart by the
// token in the path.
type tgBots struct {
	mu   sync.Mutex
	bots map[string]*tgBot
	// hold, when set, makes getUpdates ignore the caller's context and wait
	// for it to close: a receiver that never stops by itself.
	hold chan struct{}
}

type tgBot struct {
	queued   []json.RawMessage
	polls    int
	sent     []string
	conflict bool
}

func newTgBots(tokens ...string) *tgBots {
	f := &tgBots{bots: map[string]*tgBot{}}
	for _, tok := range tokens {
		f.bots[tok] = &tgBot{}
	}
	return f
}

// rxUpdateIDs numbers updates across the whole process: the service history
// that keeps a message from being answered twice outlives a test, so an id
// is never reused.
var rxUpdateIDs atomic.Int64

func (f *tgBots) queue(token, text string) {
	updateID := rxUpdateIDs.Add(1)
	raw, _ := json.Marshal(map[string]any{"update_id": updateID, "message": map[string]any{
		"message_id": updateID,
		"from":       map[string]any{"id": rxUser, "is_bot": false, "first_name": "Peer"},
		"chat":       map[string]any{"id": rxUser, "type": "private"},
		"date":       time.Now().Unix(), "text": text,
	}})
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bots[token].queued = append(f.bots[token].queued, raw)
}

func (f *tgBots) polls(token string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bots[token].polls
}

// sentOK is what the healthy bot has sent.
func (f *tgBots) sentOK() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.bots[rxOKToken].sent...)
}

func (f *tgBots) setConflict(token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bots[token].conflict = true
}

func (f *tgBots) Do(r *http.Request) (*http.Response, error) {
	rest := strings.TrimPrefix(r.URL.Path, "/bot")
	i := strings.LastIndex(rest, "/")
	token, method := rest[:i], rest[i+1:]
	reply := func(status int, body string) (*http.Response, error) {
		return &http.Response{
			StatusCode: status, Request: r, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(body)),
		}, nil
	}
	f.mu.Lock()
	bot := f.bots[token]
	f.mu.Unlock()
	if bot == nil {
		return reply(http.StatusUnauthorized, `{"ok":false,"error_code":401,"description":"Unauthorized"}`)
	}
	switch method {
	case "getUpdates":
		f.mu.Lock()
		bot.polls++
		updates, conflict := bot.queued, bot.conflict
		bot.queued = nil
		hold := f.hold
		f.mu.Unlock()
		if hold != nil {
			<-hold
			return nil, fmt.Errorf("poll: %w", context.Canceled)
		}
		if conflict {
			return reply(http.StatusConflict, `{"ok":false,"error_code":409,"description":"Conflict: terminated by other getUpdates request"}`)
		}
		if len(updates) == 0 {
			select {
			case <-r.Context().Done():
				return nil, fmt.Errorf("poll: %w", r.Context().Err())
			case <-time.After(5 * time.Millisecond):
			}
		}
		raw, _ := json.Marshal(updates)
		return reply(http.StatusOK, `{"ok":true,"result":`+string(raw)+`}`)
	case "sendMessage":
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		bot.sent = append(bot.sent, fmt.Sprint(body["text"]))
		n := len(bot.sent)
		f.mu.Unlock()
		return reply(http.StatusOK, fmt.Sprintf(`{"ok":true,"result":{"message_id":%d,"chat":{"id":%d,"type":"private"}}}`, 9000+n, rxUser))
	}
	return reply(http.StatusNotFound, `{"ok":false,"error_code":404,"description":"Not Found"}`)
}

// lockedBuf is a log sink the receivers and the test read concurrently.
type lockedBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// sleeps records the supervisor's pauses between starts and returns at once
// for the first free of them; after that it waits for the context, so a
// failing receiver does not spin.
type sleeps struct {
	mu   sync.Mutex
	got  []time.Duration
	free int
}

func (s *sleeps) sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	s.got = append(s.got, d)
	n := len(s.got)
	s.mu.Unlock()
	if n <= s.free {
		return nil
	}
	<-ctx.Done()
	return fmt.Errorf("sleep: %w", ctx.Err())
}

func (s *sleeps) all() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Duration(nil), s.got...)
}

// rxService is a telegram.messages service bound to the env var holding its
// token.
func rxService(id, tokenEnv, mode string) *core.ServiceConfig {
	svc := &core.ServiceConfig{
		ID: id, Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{core.EnvTelegramBotToken: "secret:" + tokenEnv},
		Options: map[string]string{
			core.OptionUmaAdapter:  core.UmaAdapterTelegram,
			core.OptionBotUsername: "aps_test_bot",
			"default_action":       "triage",
			"receive":              mode,
			"reply":                "text",
		},
	}
	if mode == "webhook" {
		svc.Env[core.EnvTelegramWebhookSecret] = "secret:RX_SECRET"
	}
	return svc
}

type rxRig struct {
	adapter *Adapter
	mux     *http.ServeMux
	core    *umaCore
	api     *tgBots
	sleeps  *sleeps
	logs    *lockedBuf
}

// newRxRig registers the adapter's routes as `aps serve` does, with the
// provider, uma's pacing and the supervisor's pauses replaced. It starts no
// receiver.
func newRxRig(t *testing.T, api *tgBots, freeSleeps int, stopTimeout time.Duration) *rxRig {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("APS_DATA_PATH", "")
	t.Setenv("RX_OK_TOKEN", rxOKToken)
	t.Setenv("RX_BAD_TOKEN", rxBadToken)
	t.Setenv("RX_SECRET", rxSecret)
	r := &rxRig{core: &umaCore{output: "polled reply"}, api: api, mux: http.NewServeMux(), sleeps: &sleeps{free: freeSleeps}, logs: &lockedBuf{}}
	r.adapter = NewAdapter()
	r.adapter.umaSeams = umaSeams{
		HTTP: api, Sleep: r.sleeps.sleep,
		Log: logging.NewLoggerTo(r.logs), StopTimeout: stopTimeout,
	}
	require.NoError(t, r.adapter.Start(t.Context(), nil))
	require.NoError(t, r.adapter.RegisterRoutes(r.mux, r.core))
	t.Cleanup(func() { _ = r.adapter.Stop() })
	return r
}

func (r *rxRig) receiverIDs() []string {
	r.adapter.uma.mu.Lock()
	defer r.adapter.uma.mu.Unlock()
	ids := make([]string, 0, len(r.adapter.uma.receivers))
	for id := range r.adapter.uma.receivers {
		ids = append(ids, id)
	}
	return ids
}

// stopWithin cancels the receivers' context and fails when they do not wind
// down within rxStopSlack.
func (r *rxRig) stopWithin(t *testing.T, cancel context.CancelFunc) {
	t.Helper()
	cancel()
	done := make(chan struct{})
	go func() {
		r.adapter.uma.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(rxStopSlack):
		t.Fatalf("receivers did not stop within %s of the cancellation", rxStopSlack)
	}
}

func TestUmaReceivers_StartWithServeDeliverAndStopOnShutdown(t *testing.T) {
	api := newTgBots(rxOKToken)
	r := newRxRig(t, api, 0, 0)
	require.NoError(t, core.SaveService(rxService("tg-poll", "RX_OK_TOKEN", "polling")))

	ctx, cancel := context.WithCancel(t.Context())
	require.NoError(t, r.adapter.StartReceivers(ctx))
	api.queue(rxOKToken, "hello by poll")

	umaWait(t, "reply sent", func() bool { return len(api.sentOK()) == 1 })
	runs := r.core.calls()
	require.Len(t, runs, 1, "the update ran the action")
	assert.Equal(t, []string{"polled reply"}, api.sentOK())

	r.stopWithin(t, cancel)
	assert.NoError(t, r.adapter.Stop())
}

func TestUmaReceivers_ShutdownIsBoundedWhenAReceiverWillNotStop(t *testing.T) {
	api := newTgBots(rxOKToken)
	api.hold = make(chan struct{})
	t.Cleanup(func() { close(api.hold) })
	r := newRxRig(t, api, 0, 200*time.Millisecond)
	require.NoError(t, core.SaveService(rxService("tg-poll", "RX_OK_TOKEN", "polling")))
	require.NoError(t, r.adapter.StartReceivers(t.Context()))
	umaWait(t, "receiver polling", func() bool { return api.polls(rxOKToken) >= 1 })

	finished := make(chan error, 1)
	go func() { finished <- r.adapter.Stop() }()
	select {
	case err := <-finished:
		assert.NoError(t, err)
	case <-time.After(rxStopSlack):
		t.Fatal("Stop waited for a receiver that would not stop")
	}
	assert.Contains(t, r.logs.String(), "did not stop in time")
}

func TestUmaReceivers_FailureBacksOffFromOneSecondToOneMinute(t *testing.T) {
	api := newTgBots(rxBadToken)
	api.setConflict(rxBadToken)
	r := newRxRig(t, api, 8, 0)
	require.NoError(t, core.SaveService(rxService("tg-bad", "RX_BAD_TOKEN", "polling")))
	ctx, cancel := context.WithCancel(t.Context())
	require.NoError(t, r.adapter.StartReceivers(ctx))

	umaWait(t, "eight failures", func() bool { return len(r.sleeps.all()) >= 9 })
	s := time.Second
	assert.Equal(t, []time.Duration{s, 2 * s, 4 * s, 8 * s, 16 * s, 32 * s, 60 * s, 60 * s}, r.sleeps.all()[:8])
	assert.GreaterOrEqual(t, api.polls(rxBadToken), 8, "each failure was a new attempt")

	logs := r.logs.String()
	assert.Contains(t, logs, "uma receiver failed")
	assert.Contains(t, logs, "tg-bad")
	assert.Contains(t, logs, "conflict")
	assert.Contains(t, logs, "one serving process per service")
	assert.NotContains(t, logs, rxBadToken, "the token never reaches the log")
	assert.NotContains(t, logs, "AAfixtureBadTokenNotReal")
	r.stopWithin(t, cancel)
}

func TestUmaReceivers_ARestartAfterALongHealthyRunStartsTheBackoffOver(t *testing.T) {
	api := newTgBots(rxBadToken)
	api.setConflict(rxBadToken)
	r := newRxRig(t, api, 5, 0)
	// Every look at the clock finds a minute and a bit more gone by, so each
	// run counts as a healthy one before it failed.
	var mu sync.Mutex
	now := time.Unix(1_700_000_000, 0)
	r.adapter.umaSeams.Now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(61 * time.Second)
		return now
	}
	r.adapter.uma.seams = r.adapter.umaSeams
	require.NoError(t, core.SaveService(rxService("tg-bad", "RX_BAD_TOKEN", "polling")))
	ctx, cancel := context.WithCancel(t.Context())
	require.NoError(t, r.adapter.StartReceivers(ctx))

	umaWait(t, "five failures", func() bool { return len(r.sleeps.all()) >= 5 })
	for _, d := range r.sleeps.all()[:5] {
		assert.Equal(t, time.Second, d)
	}
	r.stopWithin(t, cancel)
}

func TestUmaReceivers_AFailingReceiverDoesNotStopAHealthyOne(t *testing.T) {
	api := newTgBots(rxOKToken, rxBadToken)
	api.setConflict(rxBadToken)
	r := newRxRig(t, api, 4, 0)
	require.NoError(t, core.SaveService(rxService("tg-bad", "RX_BAD_TOKEN", "polling")))
	require.NoError(t, core.SaveService(rxService("tg-ok", "RX_OK_TOKEN", "polling")))
	// A third service whose token binding resolves to nothing never starts.
	require.NoError(t, core.SaveService(rxService("tg-unbound", "RX_NOT_SET", "polling")))
	ctx, cancel := context.WithCancel(t.Context())
	require.NoError(t, r.adapter.StartReceivers(ctx))

	api.queue(rxOKToken, "before")
	umaWait(t, "first reply", func() bool { return len(api.sentOK()) == 1 })
	umaWait(t, "failures", func() bool { return len(r.sleeps.all()) >= 5 })
	api.queue(rxOKToken, "after")
	umaWait(t, "reply after the failures", func() bool { return len(api.sentOK()) == 2 })

	logs := r.logs.String()
	assert.Contains(t, logs, "tg-bad")
	assert.Contains(t, logs, "tg-unbound")
	assert.NotContains(t, logs, "tg-ok", "the healthy service logs no failure")
	r.stopWithin(t, cancel)
}

func TestUmaReceivers_NoReceiverStartsUntilServeStartsThem(t *testing.T) {
	api := newTgBots(rxOKToken, rxBadToken)
	r := newRxRig(t, api, 0, 0)
	require.NoError(t, core.SaveService(rxService("tg-poll", "RX_OK_TOKEN", "polling")))
	require.NoError(t, core.SaveService(rxService("tg-hook", "RX_BAD_TOKEN", "webhook")))

	// Routes are registered and the adapter is running, as for any command
	// that is not `aps serve`: no receiver.
	assert.Empty(t, r.receiverIDs())
	assert.Zero(t, api.polls(rxOKToken))

	ctx, cancel := context.WithCancel(t.Context())
	require.NoError(t, r.adapter.StartReceivers(ctx))
	assert.Equal(t, []string{"tg-poll"}, r.receiverIDs(), "the webhook service keeps its lazy start")
	umaWait(t, "poll service read", func() bool { return api.polls(rxOKToken) >= 1 })
	assert.Zero(t, api.polls(rxBadToken), "a webhook service is never polled")

	// Asking twice does not start a second receiver.
	require.NoError(t, r.adapter.StartReceivers(ctx))
	assert.Len(t, r.receiverIDs(), 1)
	r.stopWithin(t, cancel)
}

func TestUmaReceivers_StartReceiversNeedsRegisteredRoutes(t *testing.T) {
	a := NewAdapter()
	assert.Error(t, a.StartReceivers(t.Context()))
}

func TestUmaReceivers_TheWebhookRouteOfAPollServiceRefusesRequests(t *testing.T) {
	api := newTgBots(rxOKToken)
	r := newRxRig(t, api, 0, 0)
	require.NoError(t, core.SaveService(rxService("tg-poll", "RX_OK_TOKEN", "polling")))
	raw, _ := json.Marshal(map[string]any{"update_id": 1, "message": map[string]any{
		"message_id": 1, "from": map[string]any{"id": rxUser, "is_bot": false, "first_name": "Peer"},
		"chat": map[string]any{"id": rxUser, "type": "private"}, "date": time.Now().Unix(), "text": "forged",
	}})
	for _, secret := range []string{"", "wrong-secret-0123456789", rxSecret} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/services/tg-poll/webhook", bytes.NewReader(raw))
		if secret != "" {
			req.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
		}
		rec := httptest.NewRecorder()
		r.mux.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code, "secret %q", secret)
	}
	assert.Empty(t, r.core.calls(), "nothing posted there reaches an action")
	assert.Empty(t, r.adapter.uma.bridges, "no bridge was built for it")
}

func TestUmaReceivers_BackoffDoublesToTheCapAndRestarts(t *testing.T) {
	var b backoff
	got := make([]time.Duration, 0, 9)
	for range 9 {
		got = append(got, b.take())
	}
	s := time.Second
	assert.Equal(t, []time.Duration{s, 2 * s, 4 * s, 8 * s, 16 * s, 32 * s, 60 * s, 60 * s, 60 * s}, got)
	b.reset()
	assert.Equal(t, s, b.take())
}
