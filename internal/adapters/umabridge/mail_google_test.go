package umabridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
	"hop.top/uma/adapter/mail/google"
)

// fakeGmail is a Gmail API stand-in for one mailbox: profile, the inbox
// listing a first synchronization reads, history, raw and metadata message
// reads, and users.messages.send. It records every request's bearer token.
type fakeGmail struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	inbox    []gmailMessage
	history  []gmailHistory
	histID   int
	sent     []string // raw sent messages, decoded
	sentBody []map[string]any
	bearer   []string
	paths    []string
}

type gmailMessage struct {
	id, thread string
	raw        []byte
}

type gmailHistory struct {
	id  int
	msg string
}

func newFakeGmail(t *testing.T) *fakeGmail {
	t.Helper()
	f := &fakeGmail{t: t, histID: 100}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// add puts a message in the inbox; later, once the receiver has synchronized,
// it arrives through history.
func (f *fakeGmail) add(id, thread string, raw []byte, viaHistory bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inbox = append(f.inbox, gmailMessage{id: id, thread: thread, raw: raw})
	if viaHistory {
		f.histID++
		f.history = append(f.history, gmailHistory{id: f.histID, msg: id})
	}
}

func (f *fakeGmail) find(id string) (gmailMessage, bool) {
	for _, m := range f.inbox {
		if m.id == id {
			return m, true
		}
	}
	return gmailMessage{}, false
}

func (f *fakeGmail) requests() ([]string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...), append([]string(nil), f.bearer...)
}

// count is how many requests were made with the method and path.
func (f *fakeGmail) count(request string) int {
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

func (f *fakeGmail) sentMessages() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent...)
}

func (f *fakeGmail) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paths = append(f.paths, r.Method+" "+r.URL.Path)
	f.bearer = append(f.bearer, r.Header.Get("Authorization"))
	path := strings.TrimPrefix(r.URL.Path, "/users/me")
	reply := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	switch {
	case path == "/profile":
		reply(map[string]any{"emailAddress": mailBox, "historyId": strconv.Itoa(f.histID)})
	case path == "/messages" && r.Method == http.MethodGet:
		var list []map[string]string
		for _, m := range f.inbox {
			if !f.viaHistory(m.id) {
				list = append(list, map[string]string{"id": m.id, "threadId": m.thread})
			}
		}
		reply(map[string]any{"messages": list})
	case path == "/messages/send":
		body, _ := io.ReadAll(r.Body)
		var sent map[string]any
		_ = json.Unmarshal(body, &sent)
		raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimRight(fmt.Sprint(sent["raw"]), "="))
		f.sent = append(f.sent, string(raw))
		f.sentBody = append(f.sentBody, sent)
		reply(map[string]any{"id": "sent-" + strconv.Itoa(len(f.sent)), "threadId": sent["threadId"], "labelIds": []string{"SENT"}})
	case strings.HasPrefix(path, "/messages/"):
		m, ok := f.find(strings.TrimPrefix(path, "/messages/"))
		if !ok {
			http.Error(w, `{"error":{"code":404,"message":"not found","status":"NOT_FOUND"}}`, http.StatusNotFound)
			return
		}
		out := map[string]any{
			"id": m.id, "threadId": m.thread, "labelIds": []string{"INBOX", "UNREAD"}, "historyId": strconv.Itoa(f.histID),
			"internalDate": strconv.FormatInt(time.Now().UnixMilli(), 10), "sizeEstimate": strconv.Itoa(len(m.raw)),
		}
		if r.URL.Query().Get("format") == "raw" {
			out["raw"] = base64.URLEncoding.EncodeToString(m.raw)
		} else {
			parsed, _ := mail.ReadMessage(strings.NewReader(string(m.raw)))
			var headers []map[string]string
			for _, h := range []string{"Subject", "Message-ID", "References", "To", "Cc"} {
				if v := parsed.Header.Get(h); v != "" {
					headers = append(headers, map[string]string{"name": h, "value": v})
				}
			}
			out["payload"] = map[string]any{"headers": headers}
		}
		reply(out)
	case path == "/history":
		start, _ := strconv.Atoi(r.URL.Query().Get("startHistoryId"))
		var records []map[string]any
		for _, h := range f.history {
			if h.id <= start {
				continue
			}
			m, _ := f.find(h.msg)
			records = append(records, map[string]any{
				"id": strconv.Itoa(h.id),
				"messagesAdded": []map[string]any{{"message": map[string]any{
					"id": m.id, "threadId": m.thread, "labelIds": []string{"INBOX", "UNREAD"},
				}}},
			})
		}
		reply(map[string]any{"history": records, "historyId": strconv.Itoa(f.histID)})
	default:
		http.Error(w, `{"error":{"code":404,"message":"not found","status":"NOT_FOUND"}}`, http.StatusNotFound)
	}
}

func (f *fakeGmail) viaHistory(id string) bool {
	for _, h := range f.history {
		if h.msg == id {
			return true
		}
	}
	return false
}

func googleService() *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: "mail-gmail", Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{
			core.EnvGoogleClientID:     "gclient",
			core.EnvGoogleClientSecret: "secret:GOOGLE_CLIENT_SECRET",
			core.EnvGoogleRefreshToken: "secret:GOOGLE_REFRESH_TOKEN",
		},
		Options: map[string]string{
			core.OptionUmaAdapter:     core.UmaAdapterGoogleMail,
			core.OptionMailAddress:    mailBox,
			"default_action":          "triage",
			core.OptionAllowedSenders: "*@example.com",
		},
	}
}

var googleSecrets = mailStore(map[string]string{"GOOGLE_CLIENT_SECRET": "gsecret-0123456789", "GOOGLE_REFRESH_TOKEN": "grefresh-0123456789"})

// googleToken is Google's token endpoint: every call mints a new access token.
func googleToken(t *testing.T) *tokenEndpoint {
	return newTokenEndpoint(t, func(n int, _ url.Values) (int, map[string]any) {
		// A lifetime inside the refresh margin: every use mints a token.
		return 200, map[string]any{"access_token": fmt.Sprintf("gaccess-%d", n), "token_type": "Bearer", "expires_in": 30}
	})
}

func newGoogleHarness(t *testing.T, gmail *fakeGmail, token *tokenEndpoint, svc *core.ServiceConfig) *mailHarness {
	t.Helper()
	return newMailHarness(t, svc, googleSecrets, func(c *Config) {
		c.Options.Mail.GmailEndpoint = gmail.srv.URL
		c.Options.OAuth.TokenURLs = map[string]string{"google": token.srv.URL + "/token"}
	}, replyWith("on it"))
}

func TestGoogleInboundRunsActionAndRepliesThroughGmail(t *testing.T) {
	gmail, token := newFakeGmail(t), googleToken(t)
	gmail.add("g1", "t1", rfc822{
		from: "Alice <" + mailPeer + ">", to: mailBox, subject: "Quote please", body: "how much",
		messageID: "<g1@example.com>", inReplyTo: "<g0@example.com>", references: "<g0@example.com>",
	}.bytes(), false)
	h := newGoogleHarness(t, gmail, token, googleService())
	require.True(t, h.bridge.Receives())
	stop := h.receive(t)

	waitFor(t, "action and reply", func() bool { return len(h.exec.calls()) == 1 && len(gmail.sentMessages()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "email", msg.Platform)
	assert.Equal(t, mailPeer, msg.Sender.ID)
	assert.Equal(t, mailBox, msg.Channel.ID)
	assert.Equal(t, "how much", msg.Text)
	assert.Equal(t, "gmail:g1", msg.ID, "the id is Gmail's, which outlives the process")
	assert.Equal(t, "Quote please", msg.PlatformMetadata["subject"])
	assert.Equal(t, "<g1@example.com>", msg.PlatformMetadata["message_id"])
	assert.Equal(t, "<g0@example.com>", msg.PlatformMetadata["in_reply_to"])
	require.NotNil(t, msg.Thread)
	assert.Equal(t, "<g0@example.com>", msg.Thread.ID)

	sent := gmail.sentMessages()[0]
	assert.Contains(t, sent, "In-Reply-To: <g1@example.com>")
	assert.Contains(t, sent, "References: <g0@example.com> <g1@example.com>")
	assert.Contains(t, sent, "Subject: Re: Quote please")
	assert.Equal(t, "on it", textOf(t, sent))
	assert.Equal(t, "t1", fmt.Sprint(gmail.sentBody[0]["threadId"]), "the reply joins Gmail's thread")
	assert.ErrorIs(t, stop(), context.Canceled)
}

func TestGoogleReceivesLaterMailFromHistoryAndNeverSetsUpPush(t *testing.T) {
	gmail, token := newFakeGmail(t), googleToken(t)
	h := newGoogleHarness(t, gmail, token, googleService())
	stop := h.receive(t)
	defer func() { _ = stop() }()
	waitFor(t, "first synchronization", func() bool {
		paths, _ := gmail.requests()
		return contains(paths, "GET /users/me/profile")
	})
	gmail.add("g2", "t2", rfc822{from: mailPeer, to: mailBox, subject: "Later", body: "from history", messageID: "<g2@example.com>"}.bytes(), true)

	waitFor(t, "mail read from history", func() bool { return len(h.exec.calls()) == 1 })
	assert.Equal(t, "from history", h.exec.calls()[0].Message.Text)
	paths, _ := gmail.requests()
	assert.NotContains(t, paths, "POST /users/me/watch", "no Pub/Sub topic is configured: the receiver polls history alone")

	rec := httptest.NewRecorder()
	h.bridge.Webhook().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}")))
	assert.Equal(t, http.StatusNotFound, rec.Code, "there is no push webhook to mount")
}

func TestGoogleRefreshesTheAccessTokenFromTheRefreshToken(t *testing.T) {
	gmail, token := newFakeGmail(t), googleToken(t)
	gmail.add("g1", "t1", rfc822{from: mailPeer, to: mailBox, subject: "s", body: "b", messageID: "<g1@example.com>"}.bytes(), false)
	h := newGoogleHarness(t, gmail, token, googleService())
	stop := h.receive(t)
	defer func() { _ = stop() }()
	waitFor(t, "reply sent", func() bool { return len(gmail.sentMessages()) == 1 })

	require.GreaterOrEqual(t, token.calls.Load(), int64(2), "short-lived tokens are renewed")
	for i := range int(token.calls.Load()) {
		form := token.form(i)
		assert.Equal(t, "refresh_token", form.Get("grant_type"))
		assert.Equal(t, "grefresh-0123456789", form.Get("refresh_token"))
		assert.Equal(t, "gclient", form.Get("client_id"))
		assert.Equal(t, "gsecret-0123456789", form.Get("client_secret"))
	}
	_, bearers := gmail.requests()
	assert.Contains(t, bearers, "Bearer gaccess-1")
	assert.Contains(t, bearers, "Bearer gaccess-2", "a later call carried a token minted by a later refresh")
	for _, b := range bearers {
		assert.True(t, strings.HasPrefix(b, "Bearer gaccess-"), b)
	}
}

func TestGoogleTokenEndpointIsNeverOperatorSupplied(t *testing.T) {
	assert.Equal(t, "https://oauth2.googleapis.com/token", googleOAuth().tokenURL)
	svc := googleService()
	svc.Options["token_url"] = "https://evil.example.com/token"
	specs, err := googleEntry.credentialSpecs(svc.Options)
	require.NoError(t, err)
	assert.Equal(t, "https://oauth2.googleapis.com/token", specs[google.PurposeGmail].OAuth.Provider.tokenURL)
}

func TestGoogleMissingRefreshTokenIsRefusedByName(t *testing.T) {
	svc := googleService()
	delete(svc.Env, core.EnvGoogleRefreshToken)
	_, err := New(t.Context(), Config{
		Service: svc, Router: stubRouter{}, Executor: &stubExecutor{fn: replyWith("x")}, Store: googleSecrets, Host: &core.UmaHostConfig{},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), core.EnvGoogleRefreshToken)
}

func TestGoogleChannelDestinationAndAddress(t *testing.T) {
	ext, dest, err := googleChannel(map[string]string{core.OptionMailAddress: "Support@EXAMPLE.com"}, nil)
	require.NoError(t, err)
	assert.Equal(t, "Support@example.com", dest)
	assert.Contains(t, string(ext.Data), "Support@example.com")
	_, dest, err = googleChannel(map[string]string{}, nil)
	require.NoError(t, err)
	assert.Equal(t, "me", dest, "without an address the inbox is the access token's user")
	_, _, err = googleChannel(map[string]string{core.OptionMailAddress: "Alice <a@example.com>"}, nil)
	require.Error(t, err)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// An out-of-office reply read from Gmail runs no action, as on every mail
// adapter: answering one starts a mail loop. A person's mail still runs.
func TestGoogleAutomatedMailRunsNoAction(t *testing.T) {
	gmail, token := newFakeGmail(t), googleToken(t)
	h := newGoogleHarness(t, gmail, token, googleService())
	stop := h.receive(t)
	defer func() { _ = stop() }()
	waitFor(t, "first synchronization", func() bool {
		paths, _ := gmail.requests()
		return contains(paths, "GET /users/me/profile")
	})
	gmail.add("g-auto", "t-auto", rfc822{from: mailPeer, to: mailBox, subject: "Out of office", body: "away", messageID: "<auto@example.com>", autoSubmitted: "auto-replied"}.bytes(), true)
	gmail.add("g-person", "t-person", rfc822{from: mailPeer, to: mailBox, subject: "Real", body: "a person", messageID: "<person@example.com>"}.bytes(), true)

	waitFor(t, "the person's mail", func() bool { return len(h.exec.calls()) == 1 })
	assert.Equal(t, "a person", h.exec.calls()[0].Message.Text)
	time.Sleep(200 * time.Millisecond)
	assert.Len(t, h.exec.calls(), 1, "the auto-reply runs nothing")
}
