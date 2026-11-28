package umabridge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/uma/adapter/chat/telegram"
)

const (
	tgBotToken = "7000001:AAfixtureTokenNotReal" // #nosec G101 -- fixture value
	tgSecret   = "hook-secret_0123456789-abcdef" // #nosec G101 -- fixture value
	tgUsername = "aps_test_bot"
	tgHeader   = telegram.HeaderSecretToken

	// tgChat is the private chat with tgUser, whose chat id is their user id;
	// tgGroup is a supergroup and tgOther another member of it.
	tgChat  = int64(1100)
	tgUser  = int64(1100)
	tgGroup = int64(-1001234567890)
	tgOther = int64(2200)
)

// fakeBotAPI stands in for api.telegram.org as the engine's HTTP client: it
// records each call and answers sendMessage.
type fakeBotAPI struct {
	mu    sync.Mutex
	calls []botCall
}

type botCall struct {
	Path string
	Body map[string]any
}

func (f *fakeBotAPI) Do(r *http.Request) (*http.Response, error) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.calls = append(f.calls, botCall{Path: r.URL.Path, Body: body})
	n := len(f.calls)
	f.mu.Unlock()
	chat, _ := body["chat_id"].(float64)
	resp := fmt.Sprintf(`{"ok":true,"result":{"message_id":%d,"chat":{"id":%d,"type":"private"}}}`, 9000+n, int64(chat))
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(resp)),
		Request:    r,
	}, nil
}

func (f *fakeBotAPI) sent() []botCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]botCall(nil), f.calls...)
}

func tgService() *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: "tg-uma", Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{
			core.EnvTelegramBotToken:      "secret:TG_TOKEN",
			core.EnvTelegramWebhookSecret: "secret:TG_SECRET",
		},
		Options: map[string]string{
			core.OptionUmaAdapter:  core.UmaAdapterTelegram,
			core.OptionBotUsername: tgUsername,
			"default_action":       "triage",
			"receive":              "webhook",
			"reply":                "text",
		},
	}
}

func tgStore(name string) (string, bool) {
	v, ok := map[string]string{"TG_TOKEN": tgBotToken, "TG_SECRET": tgSecret}[name]
	return v, ok
}

type tgHarness struct {
	*harness
	api *fakeBotAPI
}

func newTelegramHarness(t *testing.T, svc *core.ServiceConfig, fn func(msgtypes.ExecutionHandoff) (*msgtypes.ExecutionResult, error)) *tgHarness {
	t.Helper()
	api := &fakeBotAPI{}
	h := newHarnessWith(t, svc, fn, func(c *Config) {
		c.Store = tgStore
		c.HTTP = api
	})
	return &tgHarness{harness: h, api: api}
}

// tgMessage is a Bot API message update.
func tgMessage(updateID, messageID, chat int64, chatType string, from int64, text string, extra map[string]any) []byte {
	m := map[string]any{
		"message_id": messageID,
		"from":       map[string]any{"id": from, "is_bot": false, "first_name": "Peer"},
		"chat":       map[string]any{"id": chat, "type": chatType},
		"date":       time.Now().Unix(),
	}
	if text != "" {
		m["text"] = text
	}
	for k, v := range extra {
		m[k] = v
	}
	raw, _ := json.Marshal(map[string]any{"update_id": updateID, "message": m})
	return raw
}

func (h *tgHarness) post(t *testing.T, raw []byte, secret *string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.hook.URL, bytes.NewReader(raw))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	if secret != nil {
		req.Header.Set(tgHeader, *secret)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	return resp.StatusCode
}

// deliver posts an update with the right secret token and expects Telegram's
// 200.
func (h *tgHarness) deliver(t *testing.T, raw []byte) {
	t.Helper()
	secret := tgSecret
	require.Equal(t, http.StatusOK, h.post(t, raw, &secret))
}

func TestTelegramWebhookWithoutTheSecretTokenNeverReachesTheAction(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("ok"))
	raw := tgMessage(1, 10, tgChat, "private", tgUser, "hello", nil)

	wrong := "not-the-secret-0123456789"
	assert.Equal(t, http.StatusUnauthorized, h.post(t, raw, nil), "no header")
	assert.Equal(t, http.StatusUnauthorized, h.post(t, raw, &wrong), "wrong token")
	empty := ""
	assert.Equal(t, http.StatusUnauthorized, h.post(t, raw, &empty), "empty token")
	assert.Empty(t, h.exec.calls(), "a refused request never reaches the action")
	assert.Empty(t, h.api.sent())

	h.deliver(t, raw)
	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
}

func TestTelegramPrivateMessageRunsActionAndRepliesInTheChat(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("hello back"))
	h.deliver(t, tgMessage(1, 10, tgChat, "private", tgUser, "hi bot", nil))

	waitFor(t, "sendMessage", func() bool { return len(h.api.sent()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "telegram", msg.Platform)
	assert.Equal(t, "1100", msg.Sender.ID)
	assert.Equal(t, "1100", msg.Channel.ID)
	assert.Equal(t, msgtypes.ChannelTypeDirect, msg.Channel.Type)
	assert.Equal(t, "telegram:message:1100:10", msg.ID)
	assert.Equal(t, "hi bot", msg.Text)
	assert.Nil(t, msg.Thread)

	call := h.api.sent()[0]
	assert.Equal(t, "/bot"+tgBotToken+"/sendMessage", call.Path)
	assert.EqualValues(t, tgChat, call.Body["chat_id"])
	assert.Equal(t, "hello back", call.Body["text"])
	assert.NotContains(t, call.Body, "parse_mode", "text is literal, as the native provider sent it")
	reply, _ := call.Body["reply_parameters"].(map[string]any)
	assert.EqualValues(t, 10, reply["message_id"])
}

func TestTelegramGroupMessageIsAnsweredInTheGroupNotInTheSendersChat(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("to the group"))
	h.deliver(t, tgMessage(1, 21, tgGroup, "supergroup", tgOther, "anyone?", nil))

	waitFor(t, "sendMessage", func() bool { return len(h.api.sent()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "2200", msg.Sender.ID)
	assert.Equal(t, "-1001234567890", msg.Channel.ID, "the chat is the channel, not the bot")
	assert.Equal(t, msgtypes.ChannelTypeGroup, msg.Channel.Type)
	assert.EqualValues(t, tgGroup, h.api.sent()[0].Body["chat_id"], "a reply to a group goes to the group")
}

func TestTelegramForumTopicIsTheThreadAndTheReplyLandsInIt(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("in topic"))
	h.deliver(t, tgMessage(1, 31, tgGroup, "supergroup", tgOther, "topic message", map[string]any{
		"message_thread_id": 77, "is_topic_message": true,
	}))

	waitFor(t, "sendMessage", func() bool { return len(h.api.sent()) == 1 })
	msg := h.exec.calls()[0].Message
	require.NotNil(t, msg.Thread)
	assert.Equal(t, "77", msg.Thread.ID)
	assert.Equal(t, msgtypes.ThreadTypeTopic, msg.Thread.Type)
	call := h.api.sent()[0]
	assert.EqualValues(t, tgGroup, call.Body["chat_id"])
	assert.EqualValues(t, 77, call.Body["message_thread_id"])
}

func TestTelegramReplyToAMessageIsAReplyThread(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("ok"))
	h.deliver(t, tgMessage(1, 41, tgChat, "private", tgUser, "and this?", map[string]any{
		"reply_to_message": map[string]any{
			"message_id": 40, "chat": map[string]any{"id": tgChat, "type": "private"},
			"from": map[string]any{"id": tgUser}, "date": time.Now().Unix(),
		},
	}))

	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
	msg := h.exec.calls()[0].Message
	require.NotNil(t, msg.Thread)
	assert.Equal(t, "40", msg.Thread.ID)
	assert.Equal(t, msgtypes.ThreadTypeReply, msg.Thread.Type)
}

func TestTelegramMediaIsDescribedNeverFetched(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("seen"))
	h.deliver(t, tgMessage(1, 51, tgChat, "private", tgUser, "", map[string]any{
		"caption": "look at this",
		"photo": []map[string]any{
			{"file_id": "small", "file_unique_id": "s", "file_size": 100, "width": 90, "height": 90},
			{"file_id": "large", "file_unique_id": "l", "file_size": 9000, "width": 1280, "height": 720},
		},
		"document": map[string]any{"file_id": "doc1", "file_unique_id": "d", "file_name": "a.pdf", "mime_type": "application/pdf", "file_size": 42},
		"voice":    map[string]any{"file_id": "voice1", "file_unique_id": "v", "mime_type": "audio/ogg", "file_size": 7, "duration": 3},
	}))

	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "look at this", msg.Text, "the caption is the text")
	got := map[string]msgtypes.Attachment{}
	for _, a := range msg.Attachments {
		got[a.URL] = a
	}
	assert.Equal(t, "image", got["telegram:file:large"].Type, "the largest photo size")
	assert.NotContains(t, got, "telegram:file:small")
	assert.Equal(t, "file", got["telegram:file:doc1"].Type)
	assert.Equal(t, "application/pdf", got["telegram:file:doc1"].MimeType)
	assert.EqualValues(t, 42, got["telegram:file:doc1"].SizeBytes)
	assert.Equal(t, "audio", got["telegram:file:voice1"].Type)
	for _, c := range h.api.sent() {
		assert.NotContains(t, c.Path, "getFile", "media is described, never fetched")
	}
}

func TestTelegramAllowedChatsAreCheckedOnTheNormalizedMessage(t *testing.T) {
	svc := tgService()
	svc.Options["allowed_chats"] = "1100"
	h := newTelegramHarness(t, svc, replyWith("ok"))

	h.deliver(t, tgMessage(1, 60, tgGroup, "supergroup", tgOther, "from a chat outside the list", nil))
	h.deliver(t, tgMessage(2, 61, tgChat, "private", tgUser, "from the listed chat", nil))

	waitFor(t, "allowed chat runs", func() bool { return len(h.exec.calls()) == 1 })
	assert.Equal(t, "from the listed chat", h.exec.calls()[0].Message.Text)
	waitFor(t, "both handled", func() bool { return len(h.outcomes()) == 2 })
	waitFor(t, "reply", func() bool { return len(h.api.sent()) == 1 })
	assert.Len(t, h.exec.calls(), 1, "the refused chat never ran the action")
}

func TestTelegramMentionsOnlyDropsUnaddressedGroupMessages(t *testing.T) {
	svc := tgService()
	svc.Options[core.OptionMentionsOnly] = "true"
	h := newTelegramHarness(t, svc, replyWith("ok"))

	h.deliver(t, tgMessage(1, 70, tgGroup, "supergroup", tgOther, "chatter between people", nil))
	mention := "@" + tgUsername + " are you there"
	h.deliver(t, tgMessage(2, 71, tgGroup, "supergroup", tgOther, mention, map[string]any{
		"entities": []map[string]any{{"type": "mention", "offset": 0, "length": len(tgUsername) + 1}},
	}))
	h.deliver(t, tgMessage(3, 72, tgChat, "private", tgUser, "a private chat is always read", nil))

	waitFor(t, "two messages", func() bool { return len(h.exec.calls()) == 2 })
	texts := []string{h.exec.calls()[0].Message.Text, h.exec.calls()[1].Message.Text}
	assert.ElementsMatch(t, []string{mention, "a private chat is always read"}, texts)
}

func TestTelegramRedeliveredUpdateRunsTheActionOnce(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("ok"))
	raw := tgMessage(5, 80, tgChat, "private", tgUser, "once", nil)
	h.deliver(t, raw)
	h.deliver(t, raw)
	h.deliver(t, tgMessage(6, 81, tgChat, "private", tgUser, "marker", nil))

	waitFor(t, "marker", func() bool { return len(h.exec.calls()) >= 2 })
	calls := h.exec.calls()
	texts := make([]string, 0, len(calls))
	for _, c := range calls {
		texts = append(texts, c.Message.Text)
	}
	assert.ElementsMatch(t, []string{"once", "marker"}, texts)
}

// What the native provider turned into a message and the uma-hosted path
// does not: a bot command and a button press are uma interactions, and an
// edit of a message uma already holds is uma's message update. The bridge
// subscribes to received messages only, so none of them reaches an action
// (the native provider ran the action again on each of them). An edit of a
// message uma never saw is recorded as that message, and does run. This test
// records the gap; the parity table in the service documentation lists it.
func TestTelegramCommandsButtonPressesAndEditsOfKnownMessagesAreNotMessagesOnTheUmaPath(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("ok"))

	h.deliver(t, tgMessage(1, 90, tgChat, "private", tgUser, "/start", map[string]any{
		"entities": []map[string]any{{"type": "bot_command", "offset": 0, "length": 6}},
	}))
	h.deliver(t, tgMessage(2, 91, tgChat, "private", tgUser, "original", nil))
	waitFor(t, "original", func() bool { return len(h.exec.calls()) == 1 })
	edit, _ := json.Marshal(map[string]any{"update_id": 3, "edited_message": map[string]any{
		"message_id": 91, "from": map[string]any{"id": tgUser}, "chat": map[string]any{"id": tgChat, "type": "private"},
		"date": time.Now().Unix(), "edit_date": time.Now().Unix(), "text": "edited",
	}})
	h.deliver(t, edit)
	press, _ := json.Marshal(map[string]any{"update_id": 4, "callback_query": map[string]any{
		"id": "cb1", "from": map[string]any{"id": tgUser}, "data": "yes",
		"message": map[string]any{"message_id": 92, "chat": map[string]any{"id": tgChat, "type": "private"}, "date": time.Now().Unix(), "text": "pick"},
	}})
	h.deliver(t, press)
	h.deliver(t, tgMessage(5, 93, tgChat, "private", tgUser, "marker", nil))

	waitFor(t, "marker", func() bool { return len(h.exec.calls()) >= 2 })
	// The marker was recorded after the updates above, so each of them has
	// been seen by the engine by now.
	time.Sleep(200 * time.Millisecond)
	calls := h.exec.calls()
	texts := make([]string, 0, len(calls))
	for _, c := range calls {
		texts = append(texts, c.Message.Text)
	}
	assert.Equal(t, []string{"original", "marker"}, texts,
		"the command, the button press and the edit of a known message ran no action")
}

// A message of another bot runs the action, as it did on the native provider.
func TestTelegramMessageOfAnotherBotRunsTheAction(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("ok"))
	raw, _ := json.Marshal(map[string]any{"update_id": 1, "message": map[string]any{
		"message_id": 96, "from": map[string]any{"id": 3300, "is_bot": true, "first_name": "Other"},
		"chat": map[string]any{"id": tgGroup, "type": "supergroup"}, "date": time.Now().Unix(), "text": "beep",
	}})
	h.deliver(t, raw)
	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "beep", msg.Text)
	assert.Equal(t, "3300", msg.Sender.ID)
}

func TestTelegramChannelPostIsFromTheChannelItself(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("ok"))
	const channel = int64(-1009876543210)
	raw, _ := json.Marshal(map[string]any{"update_id": 1, "channel_post": map[string]any{
		"message_id": 98, "sender_chat": map[string]any{"id": channel, "type": "channel", "title": "News"},
		"chat": map[string]any{"id": channel, "type": "channel", "title": "News"}, "date": time.Now().Unix(), "text": "announcement",
	}})
	h.deliver(t, raw)
	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "-1009876543210", msg.Sender.ID, "a post names no user: the channel is the sender")
	assert.Equal(t, "-1009876543210", msg.Channel.ID)
	assert.Equal(t, msgtypes.ChannelTypeBroadcast, msg.Channel.Type)
}

func TestTelegramEditOfAnUnseenMessageIsItsFirstObservation(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("ok"))
	edit, _ := json.Marshal(map[string]any{"update_id": 1, "edited_message": map[string]any{
		"message_id": 95, "from": map[string]any{"id": tgUser}, "chat": map[string]any{"id": tgChat, "type": "private"},
		"date": time.Now().Unix(), "edit_date": time.Now().Unix(), "text": "edited before uma saw it",
	}})
	h.deliver(t, edit)
	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
	assert.Equal(t, "edited before uma saw it", h.exec.calls()[0].Message.Text)
}

func TestTelegramBridgeRefusesToStartWithoutAUsableWebhookSecret(t *testing.T) {
	for name, tc := range map[string]struct {
		store func(string) (string, bool)
		want  string
	}{
		"short secret": {
			store: func(n string) (string, bool) {
				return map[string]string{"TG_TOKEN": tgBotToken, "TG_SECRET": "short"}[n], true
			},
			want: core.EnvTelegramWebhookSecret,
		},
		"no secret": {
			store: func(n string) (string, bool) { return map[string]string{"TG_TOKEN": tgBotToken}[n], n == "TG_TOKEN" },
			want:  core.EnvTelegramWebhookSecret,
		},
		"token without a bot id": {
			store: func(n string) (string, bool) {
				return map[string]string{"TG_TOKEN": "nocolon", "TG_SECRET": tgSecret}[n], true
			},
			want: core.OptionBotID,
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := New(t.Context(), Config{
				Service: tgService(), Router: stubRouter{}, Executor: &stubExecutor{fn: replyWith("ok")},
				Store: tc.store, HTTP: &fakeBotAPI{}, Poll: 10 * time.Millisecond,
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			assert.NotContains(t, err.Error(), tgSecret)
			assert.NotContains(t, err.Error(), tgBotToken)
		})
	}
}

func TestTelegramChannelIsWebhookOnlyAndTakesTheBotIDFromTheToken(t *testing.T) {
	binding := func(name string) (string, bool) {
		return map[string]string{
			core.EnvTelegramBotToken: tgBotToken, core.EnvTelegramWebhookSecret: tgSecret,
		}[name], true
	}
	ext, destination, err := telegramChannel(map[string]string{core.OptionBotUsername: "@" + tgUsername}, binding)
	require.NoError(t, err)
	assert.Equal(t, "7000001", destination)
	var cfg telegram.Config
	require.NoError(t, json.Unmarshal(ext.Data, &cfg))
	assert.Equal(t, telegram.ReceiveWebhook, cfg.Receive, "polling needs a receiver the bridge does not run")
	assert.EqualValues(t, 7000001, cfg.BotID)
	assert.Equal(t, tgUsername, cfg.BotUsername)
	assert.False(t, cfg.MentionsOnly)
}
