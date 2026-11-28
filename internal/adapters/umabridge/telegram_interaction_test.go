package umabridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	msgtypes "hop.top/aps/internal/core/messenger"
)

// tgCommand is a Bot API message update that starts with a bot command: text
// is "/name rest", and the command entity covers "/name".
func tgCommand(updateID, messageID, chat int64, chatType string, from int64, text string, extra map[string]any) []byte {
	word, _, _ := strings.Cut(text, " ")
	fields := map[string]any{"entities": []map[string]any{{"type": "bot_command", "offset": 0, "length": len(word)}}}
	for k, v := range extra {
		fields[k] = v
	}
	return tgMessage(updateID, messageID, chat, chatType, from, text, fields)
}

// tgPress is a callback query: the press of a button on a message of chat.
func tgPress(updateID int64, queryID string, from int64, data string, chat int64, chatType string, messageID int64, thread int64) []byte {
	m := map[string]any{
		"message_id": messageID, "chat": map[string]any{"id": chat, "type": chatType},
		"date": time.Now().Unix(), "text": "pick",
	}
	if thread != 0 {
		m["message_thread_id"] = thread
	}
	raw, _ := json.Marshal(map[string]any{"update_id": updateID, "callback_query": map[string]any{
		"id": queryID, "from": map[string]any{"id": from, "is_bot": false, "first_name": "Peer"}, "data": data, "message": m,
	}})
	return raw
}

func (h *tgHarness) texts() []string {
	calls := h.exec.calls()
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		out = append(out, c.Message.Text)
	}
	return out
}

// apiMethods are the Bot API methods called so far, in order.
func (h *tgHarness) apiMethods() []string {
	calls := h.api.sent()
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		out = append(out, c.Path[strings.LastIndex(c.Path, "/")+1:])
	}
	return out
}

func TestTelegramCommandRunsTheActionWithItsTextAndRepliesInThePrivateChat(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("welcome"))
	h.deliver(t, tgCommand(1, 90, tgChat, "private", tgUser, "/start payload-1", nil))

	waitFor(t, "sendMessage", func() bool { return len(h.api.sent()) >= 1 })
	require.Len(t, h.exec.calls(), 1)
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "/start payload-1", msg.Text, "the command text, as the native provider ran it")
	assert.Equal(t, "telegram", msg.Platform)
	assert.Equal(t, "1100", msg.Sender.ID)
	assert.Equal(t, "1100", msg.Channel.ID)
	assert.Equal(t, msgtypes.ChannelTypeDirect, msg.Channel.Type)
	assert.Nil(t, msg.Thread)
	assert.Equal(t, "command", msg.PlatformMetadata["telegram_update_kind"])
	assert.Equal(t, "start", msg.PlatformMetadata["telegram_command"])
	assert.Equal(t, "1100", msg.PlatformMetadata["telegram_chat_id"])
	assert.Equal(t, "telegram:command:1100:90", msg.ID)

	call := h.api.sent()[0]
	assert.Equal(t, "/bot"+tgBotToken+"/sendMessage", call.Path)
	assert.EqualValues(t, tgChat, call.Body["chat_id"])
	assert.Equal(t, "welcome", call.Body["text"])
	assert.Equal(t, []string{"sendMessage"}, h.apiMethods(), "a command has no callback query to answer")
}

func TestTelegramCommandWithoutArgumentsIsTheBareCommand(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("ok"))
	h.deliver(t, tgCommand(1, 91, tgChat, "private", tgUser, "/help", nil))
	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
	assert.Equal(t, "/help", h.exec.calls()[0].Message.Text)
}

func TestTelegramCommandInAGroupIsAnsweredInTheGroup(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("to the group"))
	h.deliver(t, tgCommand(1, 21, tgGroup, "supergroup", tgOther, "/status now", nil))

	waitFor(t, "sendMessage", func() bool { return len(h.api.sent()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "/status now", msg.Text)
	assert.Equal(t, "2200", msg.Sender.ID)
	assert.Equal(t, "-1001234567890", msg.Channel.ID)
	assert.Equal(t, msgtypes.ChannelTypeGroup, msg.Channel.Type)
	assert.EqualValues(t, tgGroup, h.api.sent()[0].Body["chat_id"], "not the sender's private chat")
}

// The action sees the topic. The reply lands in the chat but not in the
// topic: uma's response in message mode goes to the conversation's route, a
// per-room one here, and an interaction names no message whose topic a reply
// could take. A message reply lands in its topic; this is the gap the
// service documentation lists.
func TestTelegramCommandInAForumTopicReachesTheActionWithTheTopic(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("reply"))
	h.deliver(t, tgCommand(1, 31, tgGroup, "supergroup", tgOther, "/topic", map[string]any{
		"message_thread_id": 77, "is_topic_message": true,
	}))

	waitFor(t, "sendMessage", func() bool { return len(h.api.sent()) == 1 })
	msg := h.exec.calls()[0].Message
	require.NotNil(t, msg.Thread)
	assert.Equal(t, "77", msg.Thread.ID)
	assert.Equal(t, msgtypes.ThreadTypeTopic, msg.Thread.Type)
	assert.Equal(t, "77", msg.PlatformMetadata["telegram_message_thread_id"])
	assert.EqualValues(t, tgGroup, h.api.sent()[0].Body["chat_id"])
}

func TestTelegramCommandForAnotherBotIsNotRun(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("ok"))
	h.deliver(t, tgCommand(1, 22, tgGroup, "supergroup", tgOther, "/status@some_other_bot", nil))
	h.deliver(t, tgMessage(2, 23, tgGroup, "supergroup", tgOther, "marker", nil))
	waitFor(t, "marker", func() bool { return len(h.exec.calls()) >= 1 })
	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, []string{"marker"}, h.texts())
}

func TestTelegramCallbackQueryRunsTheActionWithItsDataAndIsAcknowledgedWithoutText(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("chosen"))
	h.deliver(t, tgPress(4, "cb1", tgUser, "approve:42", tgChat, "private", 92, 0))

	waitFor(t, "answerCallbackQuery", func() bool { return len(h.api.sent()) >= 2 })
	require.Len(t, h.exec.calls(), 1)
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "approve:42", msg.Text, "the callback data, as the native provider ran it")
	assert.Equal(t, "1100", msg.Sender.ID)
	assert.Equal(t, "1100", msg.Channel.ID)
	assert.Equal(t, "callback_query", msg.PlatformMetadata["telegram_update_kind"])
	assert.Equal(t, "92", msg.PlatformMetadata["telegram_message_id"], "the message the button sits on")
	assert.Equal(t, "4", msg.PlatformMetadata["telegram_update_id"])
	assert.Equal(t, "telegram:callback:4", msg.ID)

	assert.Equal(t, []string{"sendMessage", "answerCallbackQuery"}, h.apiMethods(), "answered after the reply is sent")
	send, answer := h.api.sent()[0], h.api.sent()[1]
	assert.EqualValues(t, tgChat, send.Body["chat_id"])
	assert.Equal(t, "chosen", send.Body["text"], "an ordinary message to the chat")
	assert.Equal(t, "cb1", answer.Body["callback_query_id"])
	assert.NotContains(t, answer.Body, "text", "acknowledged without a notification")
}

func TestTelegramCallbackQueryInAForumTopicReachesTheActionWithTheTopic(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("reply"))
	h.deliver(t, tgPress(4, "cb2", tgOther, "yes", tgGroup, "supergroup", 93, 77))

	waitFor(t, "sendMessage", func() bool { return len(h.api.sent()) >= 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "yes", msg.Text)
	assert.Equal(t, "-1001234567890", msg.Channel.ID)
	assert.Equal(t, msgtypes.ChannelTypeGroup, msg.Channel.Type)
	require.NotNil(t, msg.Thread)
	assert.Equal(t, "77", msg.Thread.ID)
	assert.EqualValues(t, tgGroup, h.api.sent()[0].Body["chat_id"])
}

func TestTelegramInteractionsRespectAllowedChats(t *testing.T) {
	svc := tgService()
	svc.Options["allowed_chats"] = "1100"
	h := newTelegramHarness(t, svc, replyWith("ok"))

	h.deliver(t, tgCommand(1, 60, tgGroup, "supergroup", tgOther, "/start outside", nil))
	h.deliver(t, tgPress(2, "cbX", tgOther, "outside-press", tgGroup, "supergroup", 61, 0))
	h.deliver(t, tgCommand(3, 62, tgChat, "private", tgUser, "/start inside", nil))
	h.deliver(t, tgPress(4, "cbY", tgUser, "inside-press", tgChat, "private", 63, 0))

	waitFor(t, "both listed run", func() bool { return len(h.exec.calls()) == 2 })
	waitFor(t, "all four handled", func() bool { return len(h.outcomes()) == 4 })
	assert.ElementsMatch(t, []string{"/start inside", "inside-press"}, h.texts())
	for _, c := range h.api.sent() {
		assert.NotEqualValues(t, tgGroup, c.Body["chat_id"], "nothing is sent to the refused chat")
	}
}

func TestTelegramRedeliveredInteractionRunsTheActionOnce(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("ok"))
	command := tgCommand(5, 80, tgChat, "private", tgUser, "/start once", nil)
	press := tgPress(6, "cbR", tgUser, "once-press", tgChat, "private", 81, 0)
	h.deliver(t, command)
	h.deliver(t, command)
	h.deliver(t, press)
	h.deliver(t, press)
	h.deliver(t, tgMessage(7, 82, tgChat, "private", tgUser, "marker", nil))

	waitFor(t, "marker", func() bool { return len(h.exec.calls()) >= 3 })
	time.Sleep(200 * time.Millisecond)
	assert.ElementsMatch(t, []string{"/start once", "once-press", "marker"}, h.texts())
}

func TestTelegramAnsweredInteractionRedeliveredAfterARestartIsNotRunAgain(t *testing.T) {
	path := historyFile(t)
	command := tgCommand(5, 83, tgChat, "private", tgUser, "/start restart", nil)
	press := tgPress(6, "cbS", tgUser, "restart-press", tgChat, "private", 84, 0)

	api := &fakeBotAPI{}
	with := func(c *Config) { c.Store, c.HTTP, c.History = tgStore, api, openHistory(t, path) }
	first := &tgHarness{harness: newHarnessWith(t, tgService(), replyWith("first"), with), api: api}
	first.deliver(t, command)
	first.deliver(t, press)
	waitFor(t, "answered", func() bool { return len(first.api.sent()) >= 3 })
	first.stop()

	second := &tgHarness{harness: newHarnessWith(t, tgService(), replyWith("second"), with), api: api}
	second.deliver(t, command)
	second.deliver(t, press)
	second.deliver(t, tgMessage(7, 85, tgChat, "private", tgUser, "marker", nil))
	waitFor(t, "marker", func() bool { return len(second.exec.calls()) >= 1 })
	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, []string{"marker"}, second.texts(), "the answered interactions are not run again")
}

func TestTelegramInteractionWithoutTheSecretTokenNeverReachesTheAction(t *testing.T) {
	h := newTelegramHarness(t, tgService(), replyWith("ok"))
	wrong := "not-the-secret-0123456789"
	for name, raw := range map[string][]byte{
		"command":        tgCommand(1, 10, tgChat, "private", tgUser, "/start", nil),
		"callback query": tgPress(2, "cbZ", tgUser, "yes", tgChat, "private", 11, 0),
	} {
		assert.Equal(t, 401, h.post(t, raw, nil), name+": no header")
		assert.Equal(t, 401, h.post(t, raw, &wrong), name+": wrong token")
	}
	time.Sleep(200 * time.Millisecond)
	assert.Empty(t, h.exec.calls())
	assert.Empty(t, h.api.sent())
}
