package messenger

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/adapters/umabridge"
	"hop.top/aps/internal/core"
	"hop.top/aps/internal/logging"
)

const (
	dxApp   = "1000000000000000001"
	dxBot   = "1100000000000000001"
	dxUser  = "1400000000000000004"
	dxDM    = "1600000000000000006"
	dxToken = "discord-serve-token-fixture" // #nosec G101 -- fixture value
	dxPath  = "/gateway"
)

// fakeDiscordServe stands in for discord.com and its Gateway: the REST calls
// the receiver and the reply make, and the Gateway session a test dispatches
// into.
type fakeDiscordServe struct {
	srv *httptest.Server

	mu       sync.Mutex
	posts    []map[string]any
	paths    []string
	conn     *websocket.Conn
	seq      int64
	conns    int
	ready    chan struct{}
	finished chan struct{}
}

func newFakeDiscordServe(t *testing.T) *fakeDiscordServe {
	t.Helper()
	f := &fakeDiscordServe{ready: make(chan struct{}, 4)}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v10/", f.rest)
	mux.HandleFunc(dxPath, f.gateway)
	f.srv = httptest.NewTLSServer(mux)
	t.Cleanup(func() {
		f.srv.CloseClientConnections()
		f.srv.Close()
	})
	return f
}

func (f *fakeDiscordServe) options() umabridge.Options {
	return umabridge.Options{
		DiscordAPIURL:     f.srv.URL + "/api/v10/",
		DiscordGatewayURL: "wss://" + f.srv.Listener.Addr().String() + dxPath,
	}
}

// Do implements ports.HTTPClient.
func (f *fakeDiscordServe) Do(r *http.Request) (*http.Response, error) {
	return f.srv.Client().Do(r)
}

func (f *fakeDiscordServe) rest(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v10/")
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.paths = append(f.paths, path)
	if r.Method == http.MethodPost && strings.HasSuffix(path, "/messages") {
		f.posts = append(f.posts, map[string]any{"path": path, "content": body["content"]})
	}
	n := len(f.posts)
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case path == "gateway/bot":
		_, _ = fmt.Fprintf(w, `{"url":"wss://%s%s","session_start_limit":{"remaining":999,"reset_after":0}}`, f.srv.Listener.Addr().String(), dxPath)
	case strings.HasSuffix(path, "/messages"):
		_, _ = fmt.Fprintf(w, `{"id":"%d","channel_id":%q,"type":0}`, 1800000000000000000+n, strings.Split(path, "/")[1])
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"code":0,"message":"Unknown Route"}`))
	}
}

func (f *fakeDiscordServe) gateway(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	finished := make(chan struct{})
	f.mu.Lock()
	f.conn, f.seq, f.finished = ws, 0, finished
	f.conns++
	f.mu.Unlock()
	defer close(finished)
	f.send(ws, 10, map[string]any{"heartbeat_interval": 41250}, "")
	for {
		_, data, err := ws.Read(context.Background())
		if err != nil {
			return
		}
		var p struct {
			Op int `json:"op"`
		}
		_ = json.Unmarshal(data, &p)
		switch p.Op {
		case 1:
			f.send(ws, 11, nil, "")
		case 2:
			f.send(ws, 0, map[string]any{
				"v": 10, "session_id": "sess-1", "resume_gateway_url": "wss://" + f.srv.Listener.Addr().String() + dxPath,
				"user": map[string]any{"id": dxBot, "bot": true}, "application": map[string]any{"id": dxApp}, "guilds": []any{},
			}, "READY")
			select {
			case f.ready <- struct{}{}:
			default:
			}
		}
	}
}

func (f *fakeDiscordServe) send(ws *websocket.Conn, op int, d any, typ string) {
	frame := map[string]any{"op": op, "d": d}
	if typ != "" {
		f.mu.Lock()
		f.seq++
		frame["s"], frame["t"] = f.seq, typ
		f.mu.Unlock()
	}
	b, _ := json.Marshal(frame)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = ws.Write(ctx, websocket.MessageText, b)
}

func (f *fakeDiscordServe) dispatch(typ string, d any) {
	f.mu.Lock()
	ws := f.conn
	f.mu.Unlock()
	f.send(ws, 0, d, typ)
}

func (f *fakeDiscordServe) waitReady(t *testing.T) {
	t.Helper()
	select {
	case <-f.ready:
	case <-time.After(15 * time.Second):
		t.Fatal("the receiver never identified at the gateway")
	}
}

func (f *fakeDiscordServe) delivered() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.posts...)
}

func (f *fakeDiscordServe) connectionEnded(d time.Duration) bool {
	f.mu.Lock()
	finished := f.finished
	f.mu.Unlock()
	if finished == nil {
		return false
	}
	select {
	case <-finished:
		return true
	case <-time.After(d):
		return false
	}
}

func dxService(id, mode string) *core.ServiceConfig {
	svc := &core.ServiceConfig{
		ID: id, Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{core.EnvDiscordBotToken: "secret:RX_DC_TOKEN"},
		Options: map[string]string{
			core.OptionUmaAdapter:           core.UmaAdapterDiscord,
			core.OptionDiscordApplicationID: dxApp,
			core.OptionDiscordBotUserID:     dxBot,
			"default_action":                "triage",
			"reply":                         "text",
		},
	}
	if mode != "" {
		svc.Options["receive"] = mode
	}
	if mode == core.UmaReceiveInteractions {
		svc.Env[core.EnvDiscordPublicKey] = "secret:RX_DC_KEY"
	}
	return svc
}

func newDxRig(t *testing.T, api *fakeDiscordServe, publicKey string) *rxRig {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("APS_DATA_PATH", "")
	t.Setenv("RX_DC_TOKEN", dxToken)
	t.Setenv("RX_DC_KEY", publicKey)
	r := &rxRig{core: &umaCore{output: "gateway reply"}, mux: http.NewServeMux(), sleeps: &sleeps{free: 0}, logs: &lockedBuf{}}
	r.adapter = NewAdapter(WithUmaOptions(api.options()))
	r.adapter.umaSeams = umaSeams{HTTP: api, Sleep: r.sleeps.sleep, Log: logging.NewLoggerTo(r.logs)}
	require.NoError(t, r.adapter.Start(t.Context(), nil))
	require.NoError(t, r.adapter.RegisterRoutes(r.mux, r.core))
	t.Cleanup(func() { _ = r.adapter.Stop() })
	return r
}

func dxDirectMessage(id string) map[string]any {
	return map[string]any{
		"id": id, "channel_id": dxDM, "type": 0, "content": "hello by gateway",
		"author":    map[string]any{"id": dxUser, "username": "alice", "bot": false},
		"timestamp": time.Now().UTC().Format(time.RFC3339Nano), "mentions": []any{}, "attachments": []any{}, "embeds": []any{}, "flags": 0,
	}
}

func TestUmaReceivers_DiscordGatewayStartsWithServeDeliversAndStopsOnShutdown(t *testing.T) {
	api := newFakeDiscordServe(t)
	r := newDxRig(t, api, "")
	require.NoError(t, core.SaveService(dxService("dc-gw", "")))

	ctx, cancel := context.WithCancel(t.Context())
	require.NoError(t, r.adapter.StartReceivers(ctx))
	assert.Equal(t, []string{"dc-gw"}, r.receiverIDs(), "a gateway service is a receiver service by default")
	api.waitReady(t)
	api.dispatch("MESSAGE_CREATE", dxDirectMessage("1500000000000000001"))

	umaWait(t, "reply sent", func() bool { return len(api.delivered()) == 1 })
	require.Len(t, r.core.calls(), 1, "the message ran the action")
	assert.Equal(t, "channels/"+dxDM+"/messages", api.delivered()[0]["path"])
	assert.Equal(t, "gateway reply", api.delivered()[0]["content"])

	r.stopWithin(t, cancel)
	assert.True(t, api.connectionEnded(5*time.Second), "the Gateway connection ends with the receiver")
	assert.NoError(t, r.adapter.Stop())
	assert.NotContains(t, r.logs.String(), dxToken, "the token never reaches the log")
}

func TestUmaReceivers_DiscordWebhookRouteOfAGatewayServiceRefusesRequests(t *testing.T) {
	api := newFakeDiscordServe(t)
	r := newDxRig(t, api, "")
	require.NoError(t, core.SaveService(dxService("dc-gw", "gateway")))
	raw, _ := json.Marshal(dxDirectMessage("1500000000000000002"))
	for _, headers := range []map[string]string{
		nil,
		{"X-Signature-Ed25519": strings.Repeat("00", 64), "X-Signature-Timestamp": strconv.FormatInt(time.Now().Unix(), 10)},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/services/dc-gw/webhook", bytes.NewReader(raw))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		r.mux.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusNotFound, rec.Code)
	}
	assert.Empty(t, r.core.calls(), "nothing posted there reaches an action")
	assert.Empty(t, r.adapter.uma.bridges, "no bridge was built for it")
}

func TestUmaReceivers_DiscordInteractionsServiceStartsNoReceiverAndAnswersPingAtItsRoute(t *testing.T) {
	api := newFakeDiscordServe(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	r := newDxRig(t, api, hex.EncodeToString(pub))
	require.NoError(t, core.SaveService(dxService("dc-hook", core.UmaReceiveInteractions)))

	ctx, cancel := context.WithCancel(t.Context())
	require.NoError(t, r.adapter.StartReceivers(ctx))
	assert.Empty(t, r.receiverIDs(), "the endpoint is the service webhook: nothing to receive")

	body := []byte(`{"type":1}`)
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	sign := func(key ed25519.PrivateKey, stamp string, body []byte) string {
		return hex.EncodeToString(ed25519.Sign(key, append([]byte(stamp), body...)))
	}
	post := func(signature string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/services/dc-hook/webhook", bytes.NewReader(body))
		req.Header.Set("X-Signature-Ed25519", signature)
		req.Header.Set("X-Signature-Timestamp", stamp)
		rec := httptest.NewRecorder()
		r.mux.ServeHTTP(rec, req)
		return rec
	}

	rec := post(sign(priv, stamp, body))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"type":1}`, rec.Body.String(), "PONG, answered by uma")

	_, other, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, post(sign(other, stamp, body)).Code, "a bad signature is refused")
	assert.Equal(t, http.StatusUnauthorized, post("").Code, "so is none")
	assert.Empty(t, r.core.calls())
	// The webhook's bridge belongs to the adapter, not to the receivers' context.
	cancel()
	assert.NoError(t, r.adapter.Stop())
}
