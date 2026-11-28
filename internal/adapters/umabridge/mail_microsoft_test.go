package umabridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
	"hop.top/uma/adapter/mail/microsoft"
)

const mailTenant = "contoso.example.com"

// fakeOutlook is a Microsoft Graph stand-in for one mailbox (/me): the folders,
// the inbox delta query, message reads, and the draft, update and send calls
// of a reply. It records every request's bearer token and the draft updates.
type fakeOutlook struct {
	t   *testing.T
	srv *httptest.Server

	mu      sync.Mutex
	msgs    []graphMessage
	paths   []string
	bearer  []string
	updates []map[string]any
	drafts  int
	parents []string
	sentIDs []string
	subs    []map[string]any
}

type graphMessage struct {
	id   string
	mail rfc822
}

func newFakeOutlook(t *testing.T) *fakeOutlook {
	t.Helper()
	f := &fakeOutlook{t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeOutlook) add(id string, m rfc822) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, graphMessage{id: id, mail: m})
}

func (f *fakeOutlook) requests() (paths, bearers []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...), append([]string(nil), f.bearer...)
}

func (f *fakeOutlook) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sentIDs...)
}

func (f *fakeOutlook) update(i int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.updates[i]
}

// subscriptions are the bodies of the subscriptions the receiver created.
func (f *fakeOutlook) subscriptions() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.subs...)
}

// count is how many requests were made with the method and path.
func (f *fakeOutlook) count(request string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.paths {
		if p == request {
			n++
		}
	}
	return n
}

func recipient(addr string) map[string]any {
	return map[string]any{"emailAddress": map[string]string{"address": addr}}
}

func (g graphMessage) json() map[string]any {
	headers := []map[string]string{{"name": "Message-ID", "value": g.mail.messageID}}
	for _, h := range [][2]string{{"In-Reply-To", g.mail.inReplyTo}, {"References", g.mail.references}, {"Auto-Submitted", g.mail.autoSubmitted}} {
		if h[1] != "" {
			headers = append(headers, map[string]string{"name": h[0], "value": h[1]})
		}
	}
	return map[string]any{
		"id": g.id, "internetMessageId": g.mail.messageID, "conversationId": "conv-" + g.id, "subject": g.mail.subject,
		"from": recipient(addressOf(g.mail.from)), "toRecipients": []any{recipient(g.mail.to)},
		"body":             map[string]string{"contentType": "text", "content": g.mail.body},
		"receivedDateTime": time.Now().UTC().Format(time.RFC3339), "isDraft": false,
		"internetMessageHeaders": headers,
	}
}

func addressOf(from string) string {
	if i := strings.IndexByte(from, '<'); i >= 0 {
		return strings.TrimSuffix(from[i+1:], ">")
	}
	return from
}

func (f *fakeOutlook) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.Method+" "+r.URL.Path)
	f.bearer = append(f.bearer, r.Header.Get("Authorization"))
	reply := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if v != nil {
			_ = json.NewEncoder(w).Encode(v)
		}
	}
	path := strings.TrimPrefix(r.URL.Path, "/me")
	switch {
	case strings.HasSuffix(path, "/messages/delta"):
		folder := strings.Split(strings.TrimPrefix(path, "/mailFolders/"), "/")[0]
		seen, _ := strconv.Atoi(r.URL.Query().Get("$deltatoken"))
		var items []map[string]string
		if folder == "inbox" {
			for n, m := range f.msgs {
				if n >= seen {
					items = append(items, map[string]string{"id": m.id})
				}
			}
		}
		next := f.srv.URL + "/me/mailFolders/" + folder + "/messages/delta?%24deltatoken=" + strconv.Itoa(len(f.msgs))
		if folder != "inbox" {
			next = f.srv.URL + "/me/mailFolders/" + folder + "/messages/delta?%24deltatoken=0"
		}
		reply(http.StatusOK, map[string]any{"value": items, "@odata.deltaLink": next})
	case path == "/subscriptions" && r.Method == http.MethodPost:
		body, _ := io.ReadAll(r.Body)
		var sub map[string]any
		_ = json.Unmarshal(body, &sub)
		f.subs = append(f.subs, sub)
		sub["id"] = "sub-" + strconv.Itoa(len(f.subs))
		reply(http.StatusCreated, sub)
	case strings.HasPrefix(path, "/mailFolders/"):
		switch name := strings.TrimPrefix(path, "/mailFolders/"); name {
		case "inbox", "archive", "deleteditems":
			reply(http.StatusOK, map[string]string{"id": name + "-id", "displayName": name})
		default:
			reply(http.StatusNotFound, map[string]any{"error": map[string]string{"code": "ErrorItemNotFound", "message": "no such folder"}})
		}
	case strings.HasSuffix(path, "/createReply"):
		f.drafts++
		f.parents = append(f.parents, strings.TrimSuffix(strings.TrimPrefix(path, "/messages/"), "/createReply"))
		reply(http.StatusCreated, map[string]any{"id": "draft-" + strconv.Itoa(f.drafts), "isDraft": true})
	case strings.HasSuffix(path, "/send") && r.Method == http.MethodPost:
		f.sentIDs = append(f.sentIDs, strings.TrimSuffix(strings.TrimPrefix(path, "/messages/"), "/send"))
		reply(http.StatusAccepted, nil)
	case strings.HasPrefix(path, "/messages/") && r.Method == http.MethodPatch:
		body, _ := io.ReadAll(r.Body)
		var update map[string]any
		_ = json.Unmarshal(body, &update)
		f.updates = append(f.updates, update)
		reply(http.StatusOK, map[string]any{"id": strings.TrimPrefix(path, "/messages/"), "isDraft": true, "internetMessageId": "<sent@example.com>"})
	case strings.HasPrefix(path, "/messages/") && r.Method == http.MethodGet:
		id := strings.TrimPrefix(path, "/messages/")
		for _, m := range f.msgs {
			if m.id == id {
				reply(http.StatusOK, m.json())
				return
			}
		}
		reply(http.StatusNotFound, map[string]any{"error": map[string]string{"code": "ErrorItemNotFound", "message": "gone"}})
	default:
		reply(http.StatusNotFound, map[string]any{"error": map[string]string{"code": "NotFound", "message": r.Method + " " + r.URL.Path}})
	}
}

func microsoftService() *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: "mail-graph", Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{
			core.EnvMicrosoftClientID:     "mclient",
			core.EnvMicrosoftClientSecret: "secret:MICROSOFT_CLIENT_SECRET",
			core.EnvMicrosoftRefreshToken: "secret:MICROSOFT_REFRESH_TOKEN",
		},
		Options: map[string]string{
			core.OptionUmaAdapter:     core.UmaAdapterMicrosoftMail,
			core.OptionTeamsTenantID:  mailTenant,
			"default_action":          "triage",
			core.OptionAllowedSenders: "*@example.com",
		},
	}
}

var microsoftSecrets = mailStore(map[string]string{"MICROSOFT_CLIENT_SECRET": "msecret-0123456789", "MICROSOFT_REFRESH_TOKEN": "mrefresh-0123456789"})

func microsoftToken(t *testing.T) *tokenEndpoint {
	return newTokenEndpoint(t, func(n int, _ url.Values) (int, map[string]any) {
		return 200, map[string]any{"access_token": fmt.Sprintf("maccess-%d", n), "token_type": "Bearer", "expires_in": 30}
	})
}

func newMicrosoftHarness(t *testing.T, graph *fakeOutlook, token *tokenEndpoint, svc *core.ServiceConfig) *mailHarness {
	t.Helper()
	return newMailHarness(t, svc, microsoftSecrets, func(c *Config) {
		c.Options.Mail.GraphEndpoint = graph.srv.URL
		c.Options.OAuth.TokenURLs = map[string]string{"microsoft": token.srv.URL + "/token"}
	}, replyWith("on it"))
}

func TestMicrosoftInboundRunsActionAndRepliesThroughGraph(t *testing.T) {
	graph, token := newFakeOutlook(t), microsoftToken(t)
	graph.add("AAMk1", rfc822{
		from: "Alice <" + mailPeer + ">", to: mailBox, subject: "Quote please", body: "how much",
		messageID: "<g1@example.com>", inReplyTo: "<g0@example.com>", references: "<g0@example.com>",
	})
	h := newMicrosoftHarness(t, graph, token, microsoftService())
	require.True(t, h.bridge.Receives())
	stop := h.receive(t)

	waitFor(t, "action and reply", func() bool { return len(h.exec.calls()) == 1 && len(graph.sent()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "email", msg.Platform)
	assert.Equal(t, mailPeer, msg.Sender.ID)
	assert.Equal(t, "me", msg.Channel.ID, "without a mailbox option the inbox is the signed-in user's")
	assert.Equal(t, "how much", msg.Text)
	assert.Equal(t, "graph:AAMk1", msg.ID, "the id is Graph's immutable id, which outlives the process")
	assert.Equal(t, "Quote please", msg.PlatformMetadata["subject"])
	assert.Equal(t, "<g1@example.com>", msg.PlatformMetadata["message_id"])
	assert.Equal(t, "<g0@example.com>", msg.PlatformMetadata["in_reply_to"])
	require.NotNil(t, msg.Thread)
	assert.Equal(t, "<g0@example.com>", msg.Thread.ID)

	assert.Equal(t, []string{"draft-1"}, graph.sent(), "the reply is a draft, updated, then sent")
	assert.Equal(t, []string{"AAMk1"}, graph.parents, "created as a reply to the received message")
	update := graph.update(0)
	body, _ := update["body"].(map[string]any)
	assert.Equal(t, "on it", body["content"])
	to, _ := json.Marshal(update["toRecipients"])
	assert.Contains(t, string(to), mailPeer)
	assert.ErrorIs(t, stop(), context.Canceled)
}

func TestMicrosoftReceivesLaterMailFromDeltaAndNeverSubscribes(t *testing.T) {
	graph, token := newFakeOutlook(t), microsoftToken(t)
	h := newMicrosoftHarness(t, graph, token, microsoftService())
	stop := h.receive(t)
	defer func() { _ = stop() }()
	waitFor(t, "first delta round", func() bool {
		paths, _ := graph.requests()
		return contains(paths, "GET /me/mailFolders/inbox/messages/delta")
	})
	graph.add("AAMk2", rfc822{from: mailPeer, to: mailBox, subject: "Later", body: "from delta", messageID: "<g2@example.com>"})

	waitFor(t, "mail read from delta", func() bool { return len(h.exec.calls()) == 1 })
	assert.Equal(t, "from delta", h.exec.calls()[0].Message.Text)
	paths, _ := graph.requests()
	for _, p := range paths {
		assert.NotContains(t, p, "/subscriptions", "no notification URL is configured: the receiver polls delta alone")
	}
	rec := httptest.NewRecorder()
	h.bridge.Webhook().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/?validationToken=x", strings.NewReader("{}")))
	assert.Equal(t, http.StatusNotFound, rec.Code, "there is no notification webhook to mount, and none answers validationToken")
}

func TestMicrosoftRefreshesTheAccessTokenFromTheRefreshToken(t *testing.T) {
	graph, token := newFakeOutlook(t), microsoftToken(t)
	graph.add("AAMk1", rfc822{from: mailPeer, to: mailBox, subject: "s", body: "b", messageID: "<g1@example.com>"})
	h := newMicrosoftHarness(t, graph, token, microsoftService())
	stop := h.receive(t)
	defer func() { _ = stop() }()
	waitFor(t, "reply sent", func() bool { return len(graph.sent()) == 1 })

	require.GreaterOrEqual(t, token.calls.Load(), int64(2), "short-lived tokens are renewed")
	form := token.form(0)
	assert.Equal(t, "refresh_token", form.Get("grant_type"))
	assert.Equal(t, "mrefresh-0123456789", form.Get("refresh_token"))
	assert.Equal(t, "mclient", form.Get("client_id"))
	assert.Equal(t, "msecret-0123456789", form.Get("client_secret"))
	_, bearers := graph.requests()
	assert.Contains(t, bearers, "Bearer maccess-1")
	assert.Contains(t, bearers, "Bearer maccess-2")
}

func TestMicrosoftTokenEndpointIsTheTenantsAndNeverOperatorSupplied(t *testing.T) {
	svc := microsoftService()
	svc.Options["token_url"] = "https://evil.example.com/token"
	specs, err := microsoftEntry.credentialSpecs(svc.Options)
	require.NoError(t, err)
	assert.Equal(t, "https://login.microsoftonline.com/"+mailTenant+"/oauth2/v2.0/token", specs[microsoft.PurposeGraph].OAuth.Provider.tokenURL)

	for _, tenant := range []string{"", "a/b", "a?b", "a#b", "x y", "../x", "https://evil.example.com"} {
		_, err := microsoftEntry.credentialSpecs(map[string]string{core.OptionTeamsTenantID: tenant})
		assert.Error(t, err, "tenant %q", tenant)
	}
	for _, tenant := range []string{"common", "organizations", "consumers", "0b1f3c7e-2f5d-4a6b-9c3d-8e1f2a3b4c5d", mailTenant} {
		_, err := microsoftEntry.credentialSpecs(map[string]string{core.OptionTeamsTenantID: tenant})
		assert.NoError(t, err, "tenant %q", tenant)
	}
}

func TestMicrosoftMissingTenantOrRefreshTokenIsRefusedByName(t *testing.T) {
	cases := map[string]func(*core.ServiceConfig){
		core.OptionTeamsTenantID:      func(s *core.ServiceConfig) { delete(s.Options, core.OptionTeamsTenantID) },
		core.EnvMicrosoftRefreshToken: func(s *core.ServiceConfig) { delete(s.Env, core.EnvMicrosoftRefreshToken) },
		core.EnvMicrosoftClientID:     func(s *core.ServiceConfig) { delete(s.Env, core.EnvMicrosoftClientID) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			svc := microsoftService()
			mutate(svc)
			_, err := New(t.Context(), Config{
				Service: svc, Router: stubRouter{}, Executor: &stubExecutor{fn: replyWith("x")}, Store: microsoftSecrets, Host: &core.UmaHostConfig{},
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), name)
		})
	}
}

func TestMicrosoftChannelMailboxAndDestination(t *testing.T) {
	ext, dest, err := microsoftChannel(map[string]string{}, nil)
	require.NoError(t, err)
	assert.Equal(t, "me", dest)
	assert.Equal(t, microsoft.ConfigSchema, ext.Name)
	_, dest, err = microsoftChannel(map[string]string{core.OptionMailMailbox: "support@example.com"}, nil)
	require.NoError(t, err)
	assert.Equal(t, "support@example.com", dest)
}

// An out-of-office reply read from Graph runs no action, as on every mail
// adapter: answering one starts a mail loop. A person's mail still runs.
func TestMicrosoftAutomatedMailRunsNoAction(t *testing.T) {
	graph, token := newFakeOutlook(t), microsoftToken(t)
	h := newMicrosoftHarness(t, graph, token, microsoftService())
	stop := h.receive(t)
	defer func() { _ = stop() }()
	waitFor(t, "first delta round", func() bool {
		paths, _ := graph.requests()
		return contains(paths, "GET /me/mailFolders/inbox/messages/delta")
	})
	graph.add("AAMk-auto", rfc822{from: mailPeer, to: mailBox, subject: "Out of office", body: "away", messageID: "<auto@example.com>", autoSubmitted: "auto-replied"})
	graph.add("AAMk-person", rfc822{from: mailPeer, to: mailBox, subject: "Real", body: "a person", messageID: "<person@example.com>"})

	waitFor(t, "the person's mail", func() bool { return len(h.exec.calls()) == 1 })
	assert.Equal(t, "a person", h.exec.calls()[0].Message.Text)
	time.Sleep(200 * time.Millisecond)
	assert.Len(t, h.exec.calls(), 1, "the auto-reply runs nothing")
}
