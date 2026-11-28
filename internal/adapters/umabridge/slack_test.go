package umabridge

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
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
	msgtypes "hop.top/aps/internal/core/messenger"
)

const (
	slackTeam    = "T0123ABCD"
	slackBotUser = "U0BOT0001"
	slackUser    = "U0USER0001"
	slackRoom    = "C0ROOM0001"
	slackToken   = "xoxb-fixture-token" // #nosec G101 -- fixture value
	slackSecret  = "signing-fixture"    // #nosec G101 -- fixture value
)

// fakeSlackAPI stands in for slack.com/api: it records each Web API call and
// answers as Slack does.
type fakeSlackAPI struct {
	mu    sync.Mutex
	calls []slackCall
	seq   int
}

type slackCall struct {
	Method string
	Auth   string
	Args   map[string]any
}

// Do implements ports.HTTPClient.
func (f *fakeSlackAPI) Do(req *http.Request) (*http.Response, error) {
	raw, _ := io.ReadAll(req.Body)
	var args map[string]any
	_ = json.Unmarshal(raw, &args)
	method := strings.TrimPrefix(req.URL.Path, "/api/")
	f.mu.Lock()
	f.seq++
	n := f.seq
	f.calls = append(f.calls, slackCall{Method: method, Auth: req.Header.Get("Authorization"), Args: args})
	f.mu.Unlock()

	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	switch method {
	case "chat.postMessage":
		channel, _ := args["channel"].(string)
		_, _ = fmt.Fprintf(rec, `{"ok":true,"channel":%q,"ts":"%d.%06d"}`, channel, time.Now().Unix(), n)
	default:
		_, _ = rec.WriteString(`{"ok":false,"error":"unknown_method"}`)
	}
	return rec.Result(), nil
}

func (f *fakeSlackAPI) posts() []slackCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []slackCall
	for _, c := range f.calls {
		if c.Method == "chat.postMessage" {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeSlackAPI) methods() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.calls))
	for _, c := range f.calls {
		out = append(out, c.Method)
	}
	return out
}

func slackService() *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: "slack-uma", Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{
			core.EnvSlackBotToken:      "secret:SLACK_BOT_TOKEN",
			core.EnvSlackSigningSecret: "secret:SLACK_SIGNING_SECRET",
		},
		Options: map[string]string{
			core.OptionUmaAdapter:     "slack.chat",
			core.OptionSlackTeamID:    slackTeam,
			core.OptionSlackBotUserID: slackBotUser,
			core.OptionDefaultAction:  "triage",
			"receive":                 "webhook",
			"reply":                   "text",
		},
	}
}

func slackStore(name string) (string, bool) {
	v, ok := map[string]string{"SLACK_BOT_TOKEN": slackToken, "SLACK_SIGNING_SECRET": slackSecret}[name]
	return v, ok
}

type slackHarness struct {
	*harness
	api *fakeSlackAPI
}

func newSlackHarness(t *testing.T, svc *core.ServiceConfig, fn func(msgtypes.ExecutionHandoff) (*msgtypes.ExecutionResult, error)) *slackHarness {
	t.Helper()
	api := &fakeSlackAPI{}
	h := &harness{exec: &stubExecutor{fn: fn}}
	b, err := New(t.Context(), Config{
		Service: svc, Router: stubRouter{}, Executor: h.exec, Store: slackStore, HTTP: api, Poll: 10 * time.Millisecond,
		OnResult: func(r *msgtypes.RuntimeResult, err error) {
			h.mu.Lock()
			h.results = append(h.results, resultRecord{r, err})
			h.mu.Unlock()
		},
	})
	require.NoError(t, err)
	h.bridge = b
	h.hook = httptest.NewServer(b.Webhook())
	t.Cleanup(h.hook.Close)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			assert.NoError(t, err, "bridge run")
		case <-time.After(15 * time.Second):
			t.Error("bridge did not stop")
		}
		assert.NoError(t, b.Close(context.Background()))
	})
	return &slackHarness{harness: h, api: api}
}

// slackSignature computes X-Slack-Signature independently of the adapter, as
// Slack documents it.
func slackSignature(secret, stamp string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("v0:" + stamp + ":"))
	m.Write(body)
	return "v0=" + hex.EncodeToString(m.Sum(nil))
}

type slackReq struct {
	body        []byte
	contentType string
	secret      string
	stamp       time.Time
	// unsigned omits both signature headers.
	unsigned bool
}

func (h *slackHarness) post(t *testing.T, r slackReq) (int, string) {
	t.Helper()
	if r.contentType == "" {
		r.contentType = "application/json"
	}
	if r.secret == "" {
		r.secret = slackSecret
	}
	if r.stamp.IsZero() {
		r.stamp = time.Now()
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.hook.URL, strings.NewReader(string(r.body)))
	require.NoError(t, err)
	req.Header.Set("Content-Type", r.contentType)
	if !r.unsigned {
		stamp := strconv.FormatInt(r.stamp.Unix(), 10)
		req.Header.Set("X-Slack-Request-Timestamp", stamp)
		req.Header.Set("X-Slack-Signature", slackSignature(r.secret, stamp, r.body))
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

func (h *slackHarness) postEvent(t *testing.T, body []byte) int {
	t.Helper()
	code, _ := h.post(t, slackReq{body: body})
	return code
}

// slackEventBody is an Events API delivery of one inner event.
func slackEventBody(eventID string, event map[string]any) []byte {
	b, _ := json.Marshal(map[string]any{
		"type": "event_callback", "team_id": slackTeam, "api_app_id": "A0APP0001", "event_id": eventID, "event": event,
	})
	return b
}

var slackSeq int64

// slackTS is a fresh message ts.
func slackTS() string {
	slackSeq++
	return fmt.Sprintf("%d.%06d", time.Now().Unix(), 100000+slackSeq)
}

func slackMessage(text, ts string, extra map[string]any) map[string]any {
	ev := map[string]any{"type": "message", "channel": slackRoom, "channel_type": "channel", "user": slackUser, "text": text, "ts": ts}
	for k, v := range extra {
		ev[k] = v
	}
	return ev
}

func (h *slackHarness) handled(t *testing.T) {
	t.Helper()
	waitFor(t, "handled", func() bool { return len(h.outcomes()) >= 1 })
}

func TestSlackURLVerificationChallengeNeedsASignature(t *testing.T) {
	h := newSlackHarness(t, slackService(), replyWith("ok"))
	challenge, _ := json.Marshal(map[string]any{"type": "url_verification", "challenge": "3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P"})

	code, body := h.post(t, slackReq{body: challenge})
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P", strings.TrimSpace(body), "the challenge is echoed")

	for name, r := range map[string]slackReq{
		"unsigned":     {body: challenge, unsigned: true},
		"wrong secret": {body: challenge, secret: "another-secret"},
	} {
		t.Run(name, func(t *testing.T) {
			code, body := h.post(t, r)
			assert.Equal(t, http.StatusUnauthorized, code)
			assert.NotContains(t, body, "3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P", "no challenge for an unverified request")
		})
	}
}

func TestSlackBadOrStaleSignatureNeverReachesTheAction(t *testing.T) {
	h := newSlackHarness(t, slackService(), replyWith("ok"))
	body := slackEventBody("Ev0001", slackMessage("hello", slackTS(), nil))

	tests := map[string]slackReq{
		"wrong secret":     {body: body, secret: "another-secret"},
		"unsigned":         {body: body, unsigned: true},
		"stale, signed":    {body: body, stamp: time.Now().Add(-10 * time.Minute)},
		"future, signed":   {body: body, stamp: time.Now().Add(10 * time.Minute)},
		"just past window": {body: body, stamp: time.Now().Add(-301 * time.Second)},
	}
	for name, r := range tests {
		t.Run(name, func(t *testing.T) {
			code, _ := h.post(t, r)
			assert.Equal(t, http.StatusUnauthorized, code)
		})
	}
	t.Run("body tampered", func(t *testing.T) {
		// A valid signature over the original body, sent with another body.
		stamp := strconv.FormatInt(time.Now().Unix(), 10)
		tampered := strings.Replace(string(body), "hello", "hullo", 1)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.hook.URL, strings.NewReader(tampered))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Slack-Request-Timestamp", stamp)
		req.Header.Set("X-Slack-Signature", slackSignature(slackSecret, stamp, body))
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	})
	time.Sleep(200 * time.Millisecond)
	assert.Empty(t, h.exec.calls())
	assert.Empty(t, h.api.methods())

	// The same event, signed and fresh, goes through.
	assert.Equal(t, http.StatusOK, h.postEvent(t, body))
	waitFor(t, "run", func() bool { return len(h.exec.calls()) == 1 })
}

func TestSlackChannelMessageRunsActionAndRepliesInThread(t *testing.T) {
	h := newSlackHarness(t, slackService(), replyWith("on it"))
	ts := slackTS()

	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0010", slackMessage("where is my order", ts, nil))))
	waitFor(t, "chat.postMessage", func() bool { return len(h.api.posts()) == 1 })

	handoff := h.exec.calls()[0]
	assert.Equal(t, "slack-uma", handoff.ServiceID)
	assert.Equal(t, "slack", handoff.Provider)
	assert.Equal(t, "triage", handoff.ActionName)
	msg := handoff.Message
	require.NotNil(t, msg)
	assert.Equal(t, "slack", msg.Platform)
	assert.Equal(t, slackUser, msg.Sender.ID)
	assert.Equal(t, slackRoom, msg.Channel.ID, "the conversation is the channel, not the workspace")
	assert.Equal(t, msgtypes.ChannelTypeGroup, msg.Channel.Type)
	assert.Equal(t, slackTeam, msg.WorkspaceID)
	assert.Equal(t, "where is my order", msg.Text)
	assert.Nil(t, msg.Thread, "a top-level message has no thread")
	assert.Equal(t, "slack-uma", msg.PlatformMetadata["messenger_name"])
	assert.Equal(t, "message", msg.PlatformMetadata["slack_event_type"])
	assert.Equal(t, false, msg.PlatformMetadata["slack_bot_mentioned"])

	post := h.api.posts()[0]
	assert.Equal(t, "Bearer "+slackToken, post.Auth, "bot token resolved from the secret binding")
	assert.Equal(t, slackRoom, post.Args["channel"])
	assert.Equal(t, "on it", post.Args["text"])
	assert.Equal(t, ts, post.Args["thread_ts"], "the reply goes into the thread of the message it answers")

	h.handled(t)
	require.NoError(t, h.outcomes()[0].err)
	require.NotNil(t, h.outcomes()[0].result.Delivery)
	assert.Equal(t, "accepted", h.outcomes()[0].result.Delivery.Status)
}

func TestSlackDirectMessageAndThreadReply(t *testing.T) {
	h := newSlackHarness(t, slackService(), replyWith("ok"))
	parent := slackTS()

	dm := slackMessage("hi in dm", slackTS(), map[string]any{"channel": "D0DM000001", "channel_type": "im"})
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0020", dm)))
	reply := slackMessage("in thread", slackTS(), map[string]any{"thread_ts": parent})
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0021", reply)))
	waitFor(t, "both replies", func() bool { return len(h.api.posts()) == 2 })

	byText := map[string]*msgtypes.NormalizedMessage{}
	for _, c := range h.exec.calls() {
		byText[c.Message.Text] = c.Message
	}
	require.Contains(t, byText, "hi in dm")
	assert.Equal(t, msgtypes.ChannelTypeDirect, byText["hi in dm"].Channel.Type)
	assert.Equal(t, "D0DM000001", byText["hi in dm"].Channel.ID)

	require.Contains(t, byText, "in thread")
	require.NotNil(t, byText["in thread"].Thread)
	assert.Equal(t, parent, byText["in thread"].Thread.ID)
	assert.Equal(t, msgtypes.ThreadTypeReply, byText["in thread"].Thread.Type)

	for _, p := range h.api.posts() {
		if p.Args["channel"] == slackRoom {
			assert.Equal(t, parent, p.Args["thread_ts"], "a thread reply is answered in its thread")
		}
	}
}

func TestSlackRequireBotMention(t *testing.T) {
	svc := slackService()
	svc.Options[core.OptionSlackRequireMention] = "true"
	h := newSlackHarness(t, svc, replyWith("ok"))

	// A channel message that does not mention the bot is not run; a direct
	// message always is; a mention is, with its leading address stripped.
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0030", slackMessage("chatter", slackTS(), nil))))
	dm := slackMessage("hello bot", slackTS(), map[string]any{"channel": "D0DM000001", "channel_type": "im"})
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0031", dm)))
	mention := slackMessage("<@"+slackBotUser+"> status please", slackTS(), map[string]any{"type": "app_mention"})
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0032", mention)))

	waitFor(t, "two runs", func() bool { return len(h.exec.calls()) == 2 })
	time.Sleep(200 * time.Millisecond)
	calls := h.exec.calls()
	texts := make([]string, 0, len(calls))
	for _, c := range calls {
		texts = append(texts, c.Message.Text)
		if c.Message.Text == "status please" {
			assert.Equal(t, true, c.Message.PlatformMetadata["slack_bot_mentioned"])
			assert.Equal(t, "app_mention", c.Message.PlatformMetadata["slack_event_type"])
		}
	}
	assert.ElementsMatch(t, []string{"hello bot", "status please"}, texts)
}

func TestSlackMessageAndMentionOfOneMessageRunOnce(t *testing.T) {
	h := newSlackHarness(t, slackService(), replyWith("ok"))
	ts := slackTS()
	text := "<@" + slackBotUser + "> hello"

	// Slack sends a message event and an app_mention event for one message.
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0040", slackMessage(text, ts, nil))))
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0041", slackMessage(text, ts, map[string]any{"type": "app_mention"}))))
	waitFor(t, "run", func() bool { return len(h.exec.calls()) >= 1 })
	time.Sleep(300 * time.Millisecond)
	assert.Len(t, h.exec.calls(), 1)
	assert.Equal(t, "hello", h.exec.calls()[0].Message.Text)
}

func TestSlackRedeliveredEventRunsOnce(t *testing.T) {
	h := newSlackHarness(t, slackService(), replyWith("ok"))
	body := slackEventBody("Ev0050", slackMessage("once", slackTS(), nil))

	assert.Equal(t, http.StatusOK, h.postEvent(t, body))
	assert.Equal(t, http.StatusOK, h.postEvent(t, body), "Slack's retry is acknowledged")
	waitFor(t, "run", func() bool { return len(h.exec.calls()) >= 1 })
	time.Sleep(300 * time.Millisecond)
	assert.Len(t, h.exec.calls(), 1)
	assert.Len(t, h.api.posts(), 1)
}

func TestSlackIgnoresOwnMessagesAndRefusesOtherBots(t *testing.T) {
	h := newSlackHarness(t, slackService(), replyWith("ok"))

	own := slackMessage("echo", slackTS(), map[string]any{"user": slackBotUser})
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0060", own)))

	other := slackMessage("beep", slackTS(), map[string]any{"bot_id": "B0OTHER01", "subtype": "bot_message"})
	delete(other, "user")
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0061", other)))

	h.handled(t)
	out := h.outcomes()[0]
	require.Error(t, out.err)
	assert.True(t, msgtypes.IsSenderNotAllowed(out.err), "got %v", out.err)
	time.Sleep(200 * time.Millisecond)
	assert.Len(t, h.outcomes(), 1, "the bot's own message is dropped before it is recorded")
	assert.Empty(t, h.exec.calls())
	assert.Empty(t, h.api.methods())
}

func TestSlackEventOfAnotherWorkspaceIsAcknowledgedAndDropped(t *testing.T) {
	h := newSlackHarness(t, slackService(), replyWith("ok"))
	var body map[string]any
	require.NoError(t, json.Unmarshal(slackEventBody("Ev0070", slackMessage("hi", slackTS(), nil)), &body))
	body["team_id"] = "T0OTHER99"
	raw, _ := json.Marshal(body)

	assert.Equal(t, http.StatusOK, h.postEvent(t, raw))
	time.Sleep(200 * time.Millisecond)
	assert.Empty(t, h.exec.calls())
}

func TestSlackServicePolicyAppliesToTheNormalizedMessage(t *testing.T) {
	tests := map[string]struct {
		option, value string
		allow         bool
	}{
		"channel listed":     {"allowed_channels", slackRoom, true},
		"channel not listed": {"allowed_channels", "C0OTHER001", false},
		"user listed":        {"allowed_numbers", slackUser, true},
		"user not listed":    {"allowed_numbers", "U0OTHER001", false},
		"workspace listed":   {"allowed_guilds", slackTeam, true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			svc := slackService()
			svc.Options[tc.option] = tc.value
			h := newSlackHarness(t, svc, replyWith("ok"))
			assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0080", slackMessage("hi", slackTS(), nil))))
			h.handled(t)
			if tc.allow {
				require.NoError(t, h.outcomes()[0].err)
				assert.Len(t, h.exec.calls(), 1)
				return
			}
			assert.True(t, msgtypes.IsSenderNotAllowed(h.outcomes()[0].err))
			assert.Empty(t, h.exec.calls())
		})
	}
}

// uma describes the files of a message without staging them, and only when
// the message has no text; the native provider lists every file's private URL.
func TestSlackFilesAreDescribedNotFetched(t *testing.T) {
	h := newSlackHarness(t, slackService(), replyWith("ok"))
	files := []map[string]any{{"id": "F0FILE0001", "name": "cat.png", "mimetype": "image/png", "size": 1234, "url_private": "https://files.slack.com/files-pri/T0-F0/cat.png"}}

	only := slackMessage("", slackTS(), map[string]any{"subtype": "file_share", "files": files})
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0090", only)))
	withText := slackMessage("look at this", slackTS(), map[string]any{"subtype": "file_share", "files": files})
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0091", withText)))
	waitFor(t, "two runs", func() bool { return len(h.exec.calls()) == 2 })

	for _, c := range h.exec.calls() {
		msg := c.Message
		if msg.Text == "look at this" {
			assert.Empty(t, msg.Attachments, "files of a message with text are not reported by the adapter")
			continue
		}
		require.Len(t, msg.Attachments, 1)
		assert.Equal(t, "image", msg.Attachments[0].Type)
		assert.Equal(t, "image/png", msg.Attachments[0].MimeType)
		assert.Equal(t, int64(1234), msg.Attachments[0].SizeBytes)
		assert.Empty(t, msg.Attachments[0].URL, "no private URL is reported or fetched")
	}
}

// The native provider declares attachment support and drops them on send. The
// uma-hosted path sends the text and drops them too; it declares no attachment
// support, so the declaration matches what is honoured.
func TestSlackOutboundAttachmentsAreNotSentAndNotDeclared(t *testing.T) {
	reply := func(msgtypes.ExecutionHandoff) (*msgtypes.ExecutionResult, error) {
		return &msgtypes.ExecutionResult{Status: "success", Output: "here", Reply: &msgtypes.DeliveryRequest{
			Text:        "here is the report",
			Attachments: []msgtypes.Attachment{{Type: "file", URL: "file:///tmp/report.pdf", MimeType: "application/pdf"}},
		}}, nil
	}
	h := newSlackHarness(t, slackService(), reply)
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0100", slackMessage("report?", slackTS(), nil))))
	waitFor(t, "text reply", func() bool { return len(h.api.posts()) == 1 })

	assert.Equal(t, "here is the report", h.api.posts()[0].Args["text"])
	assert.Equal(t, []string{"chat.postMessage"}, h.api.methods(), "no file upload call is made")
	body, _ := json.Marshal(h.api.posts()[0].Args)
	assert.NotContains(t, string(body), "report.pdf")

	meta := (&provider{platform: "slack", key: "slack.chat", entry: slackEntry}).Metadata()
	assert.False(t, meta.SupportsAttachments)
	assert.Equal(t, []msgtypes.DeliveryMode{msgtypes.DeliveryModeText}, meta.DeliveryModes)
}

func TestSlackReplyOfOnlyAttachmentsFailsLoudly(t *testing.T) {
	reply := func(msgtypes.ExecutionHandoff) (*msgtypes.ExecutionResult, error) {
		return &msgtypes.ExecutionResult{Status: "success", Reply: &msgtypes.DeliveryRequest{
			Attachments: []msgtypes.Attachment{{Type: "file", URL: "file:///tmp/report.pdf"}},
		}}, nil
	}
	h := newSlackHarness(t, slackService(), reply)
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0110", slackMessage("report?", slackTS(), nil))))
	h.handled(t)
	require.Error(t, h.outcomes()[0].err, "a reply of attachments only is a failed delivery, not a silent success")
	assert.Contains(t, h.outcomes()[0].err.Error(), "only text replies are delivered")
	assert.Empty(t, h.api.methods(), "nothing is sent for a reply with no text")
}

func TestSlackInteractionsAreRecordedNotRun(t *testing.T) {
	h := newSlackHarness(t, slackService(), replyWith("ok"))
	payload, _ := json.Marshal(map[string]any{
		"type": "block_actions", "team": map[string]any{"id": slackTeam}, "api_app_id": "A0APP0001",
		"user": map[string]any{"id": slackUser}, "trigger_id": "13345224609.738474920.8088930838d88f008e0",
		"response_url": "https://hooks.slack.com/actions/T0123ABCD/1/x", "channel": map[string]any{"id": slackRoom},
		"container": map[string]any{"type": "message", "channel_id": slackRoom, "message_ts": slackTS()},
		"actions":   []map[string]any{{"type": "button", "action_id": "approve", "block_id": "b1", "value": "yes"}},
	})
	code, _ := h.post(t, slackReq{contentType: "application/x-www-form-urlencoded", body: []byte(url.Values{"payload": {string(payload)}}.Encode())})
	assert.Less(t, code, 500)
	time.Sleep(300 * time.Millisecond)
	assert.Empty(t, h.exec.calls(), "an interaction never runs an action: aps builds no feature on it")
}

func TestSlackBridgeRefusesAServiceWithoutWorkspaceOrBotUser(t *testing.T) {
	for _, option := range []string{core.OptionSlackTeamID, core.OptionSlackBotUserID} {
		t.Run(option, func(t *testing.T) {
			svc := slackService()
			delete(svc.Options, option)
			_, err := New(t.Context(), Config{Service: svc, Router: stubRouter{}, Executor: &stubExecutor{}, Store: slackStore, HTTP: &fakeSlackAPI{}})
			require.Error(t, err)
			assert.Contains(t, err.Error(), option)
		})
	}
}

// The adapter sends reply text literally: control characters as entities and
// mrkdwn off. The native provider posts the text as written, with Slack's
// default formatting.
func TestSlackReplyTextIsSentLiterally(t *testing.T) {
	h := newSlackHarness(t, slackService(), replyWith("a < b & *c*"))
	assert.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("Ev0120", slackMessage("go", slackTS(), nil))))
	waitFor(t, "chat.postMessage", func() bool { return len(h.api.posts()) == 1 })

	post := h.api.posts()[0]
	assert.Equal(t, "a &lt; b &amp; *c*", post.Args["text"])
	assert.Equal(t, false, post.Args["mrkdwn"])
}
