package umabridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

// Identities of the Discord fixtures (testdata/discord): an application and
// its bot user (different snowflakes), one guild with a channel and a thread
// of it, a member, and a direct message channel with that member.
const (
	dcApp       = "1000000000000000001"
	dcBot       = "1100000000000000001"
	dcChannel   = "1200000000000000002"
	dcGuild     = "1300000000000000003"
	dcUser      = "1400000000000000004"
	dcOtherBot  = "1400000000000000099"
	dcThread    = "1250000000000000005"
	dcDM        = "1600000000000000006"
	dcBotToken  = "discord-bot-token-fixture" // #nosec G101 -- fixture value
	dcGatewayAt = "/gateway"
)

// fakeDiscord stands in for discord.com and its Gateway as the engine's HTTP
// client: one TLS server answers the REST API under /api/v10/ and speaks the
// Gateway protocol at /gateway, in the shapes of Discord's documentation (the
// fixtures in testdata/discord are payloads of that shape). It records every
// REST call.
type fakeDiscord struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	calls    []dcCall
	seq      int
	channels map[string]map[string]any
	gw       *fakeGateway
}

type dcCall struct {
	Method string
	Path   string // under /api/v10/
	Query  string
	Auth   string
	Body   map[string]any
}

func newFakeDiscord(t *testing.T) *fakeDiscord {
	t.Helper()
	f := &fakeDiscord{
		t: t,
		channels: map[string]map[string]any{
			dcThread: {"id": dcThread, "type": 11, "parent_id": dcChannel, "guild_id": dcGuild},
		},
	}
	f.gw = &fakeGateway{f: f, ready: make(chan struct{}, 8)}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v10/", f.serveREST)
	mux.HandleFunc(dcGatewayAt, f.gw.serve)
	f.srv = httptest.NewTLSServer(mux)
	t.Cleanup(func() {
		f.srv.CloseClientConnections()
		f.srv.Close()
	})
	return f
}

// options are the host seams that point the bridge at the fake.
func (f *fakeDiscord) options() Options {
	return Options{
		DiscordAPIURL:     f.srv.URL + "/api/v10/",
		DiscordGatewayURL: "wss://" + f.srv.Listener.Addr().String() + dcGatewayAt,
	}
}

// Do implements ports.HTTPClient over the TLS server's own client.
func (f *fakeDiscord) Do(r *http.Request) (*http.Response, error) {
	return f.srv.Client().Do(r)
}

func (f *fakeDiscord) serveREST(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v10/")
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.calls = append(f.calls, dcCall{Method: r.Method, Path: path, Query: r.URL.RawQuery, Auth: r.Header.Get("Authorization"), Body: body})
	f.seq++
	id := fmt.Sprintf("%d", 1800000000000000000+f.seq)
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	parts := strings.Split(path, "/")
	switch {
	case path == "gateway/bot":
		_, _ = fmt.Fprintf(w, `{"url":"wss://%s%s","shards":1,"session_start_limit":{"total":1000,"remaining":999,"reset_after":86400000,"max_concurrency":1}}`,
			f.srv.Listener.Addr().String(), dcGatewayAt)
	case len(parts) == 2 && parts[0] == "channels" && r.Method == http.MethodGet:
		f.mu.Lock()
		ch, ok := f.channels[parts[1]]
		f.mu.Unlock()
		if !ok {
			ch = map[string]any{"id": parts[1], "type": 0, "guild_id": dcGuild}
		}
		_ = json.NewEncoder(w).Encode(ch)
	case len(parts) == 3 && parts[0] == "channels" && parts[2] == "messages" && r.Method == http.MethodPost:
		f.message(w, id, parts[1], body)
	case len(parts) == 4 && parts[0] == "interactions" && parts[3] == "callback":
		w.WriteHeader(http.StatusNoContent)
	case len(parts) >= 3 && parts[0] == "webhooks":
		switch r.Method {
		case http.MethodGet:
			_, _ = fmt.Fprintf(w, `{"id":%q,"channel_id":%q,"flags":0,"type":20}`, id, dcChannel)
		default:
			f.message(w, id, dcChannel, body)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Unknown Route","code":0}`))
	}
}

func (f *fakeDiscord) message(w http.ResponseWriter, id, channel string, body map[string]any) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": id, "channel_id": channel, "content": body["content"], "type": 0, "flags": 0,
		"author": map[string]any{"id": dcBot, "bot": true}, "timestamp": time.Now().UTC().Format(time.RFC3339Nano),
	})
}

// sent are the REST calls so far.
func (f *fakeDiscord) sent() []dcCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]dcCall(nil), f.calls...)
}

// where are the REST calls that deliver text: a message posted to a channel,
// or the answer of an interaction.
func (f *fakeDiscord) deliveries() []dcCall {
	var out []dcCall
	for _, c := range f.sent() {
		switch {
		case c.Method == http.MethodPost && strings.HasSuffix(c.Path, "/messages") && strings.HasPrefix(c.Path, "channels/"):
			out = append(out, c)
		case strings.HasPrefix(c.Path, "webhooks/") && c.Method != http.MethodGet:
			out = append(out, c)
		}
	}
	return out
}

// fakeGateway is the Gateway side: Hello with a long heartbeat interval, ACKs
// for heartbeats, READY (a session, the bot user and the application) for an
// Identify that carries the bot token, and the dispatches a test sends.
type fakeGateway struct {
	f     *fakeDiscord
	ready chan struct{}

	mu         sync.Mutex
	conn       *websocket.Conn
	seq        int64
	identifies []map[string]any
	conns      int
	closed     chan struct{}
}

func (g *fakeGateway) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("v") != "10" || r.URL.Query().Get("encoding") != "json" {
		http.Error(w, "unknown gateway", http.StatusNotFound)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(1 << 20)
	g.mu.Lock()
	g.conn, g.seq = ws, 0
	g.conns++
	closed := make(chan struct{})
	g.closed = closed
	g.mu.Unlock()
	defer close(closed)
	g.send(ws, 10, map[string]any{"heartbeat_interval": 41250}, nil, "")
	for {
		_, data, err := ws.Read(context.Background())
		if err != nil {
			return
		}
		var p struct {
			Op int             `json:"op"`
			D  json.RawMessage `json:"d"`
		}
		if json.Unmarshal(data, &p) != nil {
			continue
		}
		switch p.Op {
		case 1:
			g.send(ws, 11, nil, nil, "")
		case 2:
			var d map[string]any
			_ = json.Unmarshal(p.D, &d)
			g.mu.Lock()
			g.identifies = append(g.identifies, d)
			g.mu.Unlock()
			if d["token"] != dcBotToken {
				_ = ws.Close(websocket.StatusCode(4004), "Authentication failed.")
				return
			}
			g.dispatchOn(ws, "READY", map[string]any{
				"v": 10, "session_id": "sess-1", "resume_gateway_url": "wss://" + g.f.srv.Listener.Addr().String() + dcGatewayAt,
				"user": map[string]any{"id": dcBot, "bot": true}, "application": map[string]any{"id": dcApp}, "guilds": []any{},
			})
			select {
			case g.ready <- struct{}{}:
			default:
			}
		}
	}
}

func (g *fakeGateway) send(ws *websocket.Conn, op int, d any, s *int64, t string) {
	frame := map[string]any{"op": op, "d": d}
	if s != nil {
		frame["s"] = *s
	}
	if t != "" {
		frame["t"] = t
	}
	b, _ := json.Marshal(frame)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = ws.Write(ctx, websocket.MessageText, b)
}

func (g *fakeGateway) dispatchOn(ws *websocket.Conn, typ string, d any) {
	g.mu.Lock()
	g.seq++
	seq := g.seq
	g.mu.Unlock()
	g.send(ws, 0, d, &seq, typ)
}

// dispatch sends an event on the current connection.
func (g *fakeGateway) dispatch(t *testing.T, typ string, d any) {
	t.Helper()
	g.mu.Lock()
	ws := g.conn
	g.mu.Unlock()
	require.NotNil(t, ws, "no gateway connection")
	g.dispatchOn(ws, typ, d)
}

// waitReady waits for the next Identify answered with READY.
func (g *fakeGateway) waitReady(t *testing.T) {
	t.Helper()
	select {
	case <-g.ready:
	case <-time.After(15 * time.Second):
		t.Fatal("the receiver never identified at the gateway")
	}
}

// connected reports how many connections the gateway accepted, and the
// identify payloads it saw.
func (g *fakeGateway) seen() (conns int, identifies []map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.conns, append([]map[string]any(nil), g.identifies...)
}

// disconnected reports whether the current connection has ended.
func (g *fakeGateway) disconnected(d time.Duration) bool {
	g.mu.Lock()
	closed := g.closed
	g.mu.Unlock()
	if closed == nil {
		return false
	}
	select {
	case <-closed:
		return true
	case <-time.After(d):
		return false
	}
}

// dcFixture loads testdata/discord/<name>.json, and applies overrides: each
// key is a field of the top level, and a nil value removes it.
func dcFixture(t *testing.T, name string, overrides map[string]any) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "discord", name+".json"))
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	for k, v := range overrides {
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	return m
}
