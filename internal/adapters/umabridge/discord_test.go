package umabridge

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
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

// intentMessageContent is Discord's privileged MESSAGE_CONTENT intent bit.
const intentMessageContent = 1 << 15

func dcService() *core.ServiceConfig {
	return &core.ServiceConfig{
		ID: "dc-uma", Type: "message", Adapter: core.AdapterUma, Profile: "assistant",
		Env: map[string]string{core.EnvDiscordBotToken: "secret:DC_TOKEN"},
		Options: map[string]string{
			core.OptionUmaAdapter:           core.UmaAdapterDiscord,
			core.OptionDiscordApplicationID: dcApp,
			core.OptionDiscordBotUserID:     dcBot,
			"default_action":                "triage",
			"reply":                         "text",
		},
	}
}

// dcInteractionsService takes interactions at the service webhook, verified
// with the application's public key.
func dcInteractionsService() *core.ServiceConfig {
	svc := dcService()
	svc.Options["receive"] = core.UmaReceiveInteractions
	svc.Env[core.EnvDiscordPublicKey] = "secret:DC_PUBLIC_KEY"
	return svc
}

func dcStoreFor(publicKey string) core.SecretLookup {
	return func(name string) (string, bool) {
		v, ok := map[string]string{"DC_TOKEN": dcBotToken, "DC_PUBLIC_KEY": publicKey}[name]
		return v, ok && v != ""
	}
}

type dcHarness struct {
	*harness
	api *fakeDiscord
}

func newDiscordHarness(t *testing.T, svc *core.ServiceConfig, fn func(msgtypes.ExecutionHandoff) (*msgtypes.ExecutionResult, error)) *dcHarness {
	t.Helper()
	return newDiscordHarnessOn(t, newFakeDiscord(t), svc, fn, nil)
}

func newDiscordHarnessOn(t *testing.T, api *fakeDiscord, svc *core.ServiceConfig, fn func(msgtypes.ExecutionHandoff) (*msgtypes.ExecutionResult, error), more func(*Config)) *dcHarness {
	t.Helper()
	h := newHarnessWith(t, svc, fn, func(c *Config) {
		c.Store = dcStoreFor("")
		c.HTTP = api
		c.Options = api.options()
		if more != nil {
			more(c)
		}
	})
	return &dcHarness{harness: h, api: api}
}

// receive runs the bridge's receiver until the returned stop is called, which
// reports what Receive returned, and waits for the Gateway to be identified.
func (h *dcHarness) receive(t *testing.T) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- h.bridge.Receive(ctx) }()
	var once sync.Once
	var result error
	stop = func() error {
		once.Do(func() {
			cancel()
			select {
			case result = <-done:
			case <-time.After(10 * time.Second):
				t.Error("receiver did not stop")
			}
		})
		return result
	}
	t.Cleanup(func() { _ = stop() })
	h.api.gw.waitReady(t)
	return stop
}

func (h *dcHarness) texts() []string {
	calls := h.exec.calls()
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		out = append(out, c.Message.Text)
	}
	return out
}

// quiet waits long enough for a message that would run to have run.
func quiet() { time.Sleep(300 * time.Millisecond) }

func TestDiscordGatewayMessageRunsActionAndRepliesInTheChannel(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("on it"))
	require.True(t, h.bridge.Receives())
	stop := h.receive(t)
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_guild_mention", nil))

	waitFor(t, "channel message", func() bool { return len(h.api.deliveries()) == 1 })
	require.Len(t, h.exec.calls(), 1)
	handoff := h.exec.calls()[0]
	assert.Equal(t, "dc-uma", handoff.ServiceID)
	assert.Equal(t, "discord", handoff.Provider)
	msg := handoff.Message
	assert.Equal(t, "discord", msg.Platform)
	assert.Equal(t, "1500000000000000001", msg.ID)
	assert.Equal(t, dcUser, msg.Sender.ID)
	assert.Equal(t, dcChannel, msg.Channel.ID)
	assert.Equal(t, msgtypes.ChannelTypeGroup, msg.Channel.Type)
	assert.Equal(t, dcGuild, msg.WorkspaceID)
	assert.Equal(t, "where is my order", msg.Text, "the mention of the bot is stripped")
	assert.Nil(t, msg.Thread)
	assert.Equal(t, dcChannel, msg.PlatformMetadata["discord_channel_id"])
	assert.Equal(t, dcGuild, msg.PlatformMetadata["discord_guild_id"])
	assert.Equal(t, true, msg.PlatformMetadata["discord_bot_mentioned"])

	call := h.api.deliveries()[0]
	assert.Equal(t, http.MethodPost, call.Method)
	assert.Equal(t, "channels/"+dcChannel+"/messages", call.Path, "in the channel, not the sender's direct messages")
	assert.Equal(t, "Bot "+dcBotToken, call.Auth)
	assert.Equal(t, "on it", call.Body["content"])
	assert.Equal(t, map[string]any{"parse": []any{}}, call.Body["allowed_mentions"], "a reply never pings anyone")
	ref, _ := call.Body["message_reference"].(map[string]any)
	assert.Equal(t, "1500000000000000001", ref["message_id"], "a reply to the message")

	conns, identifies := h.api.gw.seen()
	assert.Equal(t, 1, conns)
	require.Len(t, identifies, 1)
	intents, _ := identifies[0]["intents"].(float64)
	assert.Zero(t, int(intents)&intentMessageContent, "mentions only: the privileged content intent is not asked for")
	assert.ErrorIs(t, stop(), context.Canceled, "the receiver ends with the context that stopped it")
}

func TestDiscordDirectMessageIsDirectAndAnsweredThere(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("hi alice"))
	h.receive(t)
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", nil))

	waitFor(t, "dm reply", func() bool { return len(h.api.deliveries()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "hello in private", msg.Text, "a direct message needs no mention")
	assert.Equal(t, dcDM, msg.Channel.ID)
	assert.Equal(t, msgtypes.ChannelTypeDirect, msg.Channel.Type)
	assert.Empty(t, msg.WorkspaceID)
	assert.Equal(t, dcUser, msg.Sender.ID)
	assert.Equal(t, "channels/"+dcDM+"/messages", h.api.deliveries()[0].Path)
}

// The action sees the thread. See below for where its reply goes.
func TestDiscordThreadMessageIsAThreadOfItsChannel(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("in the thread"))
	h.receive(t)
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_thread", nil))

	waitFor(t, "thread reply", func() bool { return len(h.api.deliveries()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "follow up in the thread", msg.Text, "the older <@!id> mention form is stripped too")
	assert.Equal(t, dcChannel, msg.Channel.ID, "the channel the thread hangs off")
	require.NotNil(t, msg.Thread)
	assert.Equal(t, dcThread, msg.Thread.ID)
	assert.Equal(t, msgtypes.ThreadTypeTopic, msg.Thread.Type)
	assert.Equal(t, dcThread, msg.PlatformMetadata["discord_channel_id"])
	assert.Equal(t, dcChannel, msg.PlatformMetadata["discord_parent_channel_id"])

	// uma answers on the route of the conversation, and a per-room one is the
	// channel a thread hangs off: the reply is posted there, as a plain message
	// (Discord replies need the quoted message in the same channel). This is
	// the gap the service documentation lists.
	call := h.api.deliveries()[0]
	assert.Equal(t, "channels/"+dcChannel+"/messages", call.Path)
	assert.NotContains(t, call.Body, "message_reference")
	var asked bool
	for _, c := range h.api.sent() {
		asked = asked || c.Path == "channels/"+dcThread
	}
	assert.True(t, asked, "the thread's parent is read once from Discord")
}

func TestDiscordReplyMessageIsAThreadOfTheMessageItQuotes(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("ok"))
	h.receive(t)
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_guild_mention", map[string]any{
		"id": "1500000000000000010", "type": 19,
		"message_reference": map[string]any{"message_id": "1500000000000000009", "channel_id": dcChannel, "guild_id": dcGuild},
	}))

	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
	msg := h.exec.calls()[0].Message
	require.NotNil(t, msg.Thread)
	assert.Equal(t, "1500000000000000009", msg.Thread.ID)
	assert.Equal(t, msgtypes.ThreadTypeReply, msg.Thread.Type)
}

func TestDiscordGuildMessageNeedsAMentionDirectOnesDoNot(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("ok"))
	h.receive(t)
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_guild_plain", nil))
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", nil))
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_guild_mention", nil))

	waitFor(t, "both addressed messages", func() bool { return len(h.exec.calls()) == 2 })
	quiet()
	assert.ElementsMatch(t, []string{"hello in private", "where is my order"}, h.texts())
}

func TestDiscordMessageOfAnotherBotIsNotRun(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("ok"))
	h.receive(t)
	// The fixture addresses the bot, which the default policy runs; this one
	// mentions nobody.
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", map[string]any{
		"id": "1500000000000000006", "content": "automated hello",
		"author": map[string]any{"id": dcOtherBot, "username": "other-bot", "bot": true},
	}))
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", nil))

	waitFor(t, "marker", func() bool { return len(h.exec.calls()) == 1 })
	quiet()
	assert.Equal(t, []string{"hello in private"}, h.texts())
	waitFor(t, "both handled", func() bool { return len(h.outcomes()) == 2 })
}

func TestDiscordMessageOfTheBotItselfIsNotRun(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("ok"))
	h.receive(t)
	own := dcFixture(t, "message_dm", map[string]any{"id": "1500000000000000020"})
	own["author"] = map[string]any{"id": dcBot, "username": "aps-bot", "bot": true}
	h.api.gw.dispatch(t, "MESSAGE_CREATE", own)
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", nil))

	waitFor(t, "marker", func() bool { return len(h.exec.calls()) == 1 })
	quiet()
	assert.Equal(t, []string{"hello in private"}, h.texts(), "what the bot wrote is never run, whoever relays it")
}

func TestDiscordAttachmentOnlyMessageIsDescribedNotFetched(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("seen"))
	h.receive(t)
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_attachment", nil))

	waitFor(t, "action", func() bool { return len(h.exec.calls()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Empty(t, msg.Text)
	require.Len(t, msg.Attachments, 1)
	assert.Equal(t, "image", msg.Attachments[0].Type)
	assert.Equal(t, "image/png", msg.Attachments[0].MimeType)
	assert.EqualValues(t, 2048, msg.Attachments[0].SizeBytes)
	assert.Empty(t, msg.Attachments[0].URL, "uma describes the file; aps does not fetch it")
}

func TestDiscordAllowlistsApplyToMessages(t *testing.T) {
	// The three listed messages are the same member's mention in the channel,
	// the thread of that channel and a direct message; each allowlist lets
	// some of them through.
	cases := []struct {
		name   string
		option string
		value  string
		want   []string
	}{
		{"channels", "allowed_channels", dcChannel, []string{"where is my order", "follow up in the thread"}},
		{"guilds", "allowed_guilds", dcGuild, []string{"where is my order", "follow up in the thread"}},
		{"users", "allowed_numbers", dcUser, []string{"where is my order", "follow up in the thread", "hello in private"}},
		{"other user", "allowed_numbers", dcOtherBot, nil},
		{"other guild", "allowed_guilds", "1300000000000000099", nil},
		{"direct channel only", "allowed_channels", dcDM, []string{"hello in private"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := dcService()
			svc.Options[tc.option] = tc.value
			h := newDiscordHarness(t, svc, replyWith("ok"))
			h.receive(t)
			h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_guild_mention", nil))
			h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_thread", nil))
			h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", nil))

			waitFor(t, "all handled", func() bool { return len(h.outcomes()) == 3 })
			quiet()
			assert.ElementsMatch(t, tc.want, h.texts())
			assert.Len(t, h.api.deliveries(), len(tc.want), "nothing is sent for a refused message")
		})
	}
}

func TestDiscordRedeliveredMessageRunsOnce(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("ok"))
	h.receive(t)
	mention := dcFixture(t, "message_guild_mention", nil)
	h.api.gw.dispatch(t, "MESSAGE_CREATE", mention)
	h.api.gw.dispatch(t, "MESSAGE_CREATE", mention)
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", nil))

	waitFor(t, "marker", func() bool { return len(h.exec.calls()) >= 2 })
	quiet()
	assert.ElementsMatch(t, []string{"where is my order", "hello in private"}, h.texts())
	assert.Len(t, h.api.deliveries(), 2)
}

func TestDiscordAnsweredMessageRedeliveredAfterARestartIsNotRunAgain(t *testing.T) {
	path := historyFile(t)
	api := newFakeDiscord(t)
	with := func(c *Config) { c.History = openHistory(t, path) }
	first := newDiscordHarnessOn(t, api, dcService(), replyWith("first"), with)
	first.receive(t)
	first.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_guild_mention", nil))
	waitFor(t, "answered", func() bool { return len(first.api.deliveries()) == 1 })
	first.stop()

	second := newDiscordHarnessOn(t, api, dcService(), replyWith("second"), with)
	second.receive(t)
	second.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_guild_mention", nil))
	second.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", nil))
	waitFor(t, "marker", func() bool { return len(second.exec.calls()) >= 1 })
	quiet()
	assert.Equal(t, []string{"hello in private"}, second.texts(), "the answered message is not run again")
}

func TestDiscordReceiverStopsWithItsContextAndEndsTheGatewayConnection(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("ok"))
	stop := h.receive(t)
	conns, _ := h.api.gw.seen()
	assert.Equal(t, 1, conns)

	assert.ErrorIs(t, stop(), context.Canceled)
	assert.True(t, h.api.gw.disconnected(5*time.Second), "the connection is dropped when the receiver stops")

	// A second Receive over the same bridge is a fresh receiver.
	again := h.receive(t)
	conns, _ = h.api.gw.seen()
	assert.Equal(t, 2, conns)
	assert.ErrorIs(t, again(), context.Canceled)
}

func TestDiscordGatewayRefusingTheTokenEndsTheReceiverWithoutTheToken(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("never"))
	svc := dcService()
	bad := func(name string) (string, bool) {
		if name == "DC_TOKEN" {
			return "a-token-discord-refuses", true
		}
		return "", false
	}
	b, err := New(t.Context(), Config{
		Service: svc, Router: stubRouter{}, Executor: &stubExecutor{fn: replyWith("x")},
		Store: bad, HTTP: h.api, Options: h.api.options(), Host: &core.UmaHostConfig{},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = b.Close(context.Background()) })

	err = b.Receive(t.Context())
	require.Error(t, err)
	class, reason := ErrorSummary(err)
	assert.Equal(t, "unauthorized", class)
	assert.NotEmpty(t, reason)
	assert.NotContains(t, err.Error(), "a-token-discord-refuses")
	assert.NotContains(t, reason, "a-token-discord-refuses")
}

func TestDiscordGatewayServiceRefusesWebhookRequests(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("never"))
	key, _ := signingKey(t)
	for name, req := range map[string]*http.Request{
		"message json":    mustRequest(t, dcFixture(t, "message_guild_mention", nil), nil),
		"signed ping":     signedInteraction(t, key, map[string]any{"type": 1}),
		"signed command":  signedInteraction(t, key, dcFixture(t, "interaction_command", nil)),
		"unsigned empty":  mustRequest(t, map[string]any{}, nil),
		"signed message ": signedInteraction(t, key, dcFixture(t, "message_dm", nil)),
	} {
		rec := doWebhook(t, h.hook.URL, req)
		assert.Equal(t, http.StatusNotFound, rec, name)
	}
	quiet()
	assert.Empty(t, h.exec.calls(), "no request reaches the action")
	assert.Empty(t, h.api.deliveries())
}

func TestDiscordGatewayRunsSlashCommandsAndAnswersThemWithRespond(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("it is in the post"))
	h.receive(t)
	h.api.gw.dispatch(t, "INTERACTION_CREATE", dcFixture(t, "interaction_command", nil))

	waitFor(t, "answer", func() bool { return len(h.api.deliveries()) == 1 })
	require.Len(t, h.exec.calls(), 1)
	msg := h.exec.calls()[0].Message
	assert.Equal(t, `/status {"item":"order-42"}`, msg.Text)
	assert.Equal(t, "discord", msg.Platform)
	assert.Equal(t, dcUser, msg.Sender.ID)
	assert.Equal(t, dcChannel, msg.Channel.ID)
	assert.Equal(t, "command", msg.PlatformMetadata["discord_update_kind"])
	assert.Equal(t, "status", msg.PlatformMetadata["discord_command"])
	assert.Equal(t, "discord:interaction:1700000000000000001", msg.ID)
	assert.Nil(t, msg.Thread)

	// Acknowledged with the deferral, then answered by editing it.
	var callbacks []dcCall
	for _, c := range h.api.sent() {
		if strings.HasPrefix(c.Path, "interactions/") {
			callbacks = append(callbacks, c)
		}
	}
	require.Len(t, callbacks, 1)
	assert.Equal(t, "interactions/1700000000000000001/aW50ZXJhY3Rpb24tdG9rZW4tb25l/callback", callbacks[0].Path)
	assert.EqualValues(t, 5, callbacks[0].Body["type"])
	answer := h.api.deliveries()[0]
	assert.Equal(t, http.MethodPatch, answer.Method)
	assert.Equal(t, "webhooks/"+dcApp+"/aW50ZXJhY3Rpb24tdG9rZW4tb25l/messages/@original", answer.Path)
	assert.Empty(t, answer.Auth, "the interaction token authenticates it; the bot token is not sent")
	assert.Equal(t, "it is in the post", answer.Body["content"])
}

func TestDiscordGatewayRunsComponentPressesAndAnswersThemWithRespond(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("approved"))
	h.receive(t)
	h.api.gw.dispatch(t, "INTERACTION_CREATE", dcFixture(t, "interaction_component", nil))

	waitFor(t, "answer", func() bool { return len(h.api.deliveries()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, "approve:42", msg.Text, "the custom id of the control")
	assert.Equal(t, "component", msg.PlatformMetadata["discord_update_kind"])
	assert.Equal(t, dcChannel, msg.Channel.ID)

	answer := h.api.deliveries()[0]
	assert.Equal(t, http.MethodPost, answer.Method)
	assert.Equal(t, "webhooks/"+dcApp+"/aW50ZXJhY3Rpb24tdG9rZW4tdHdv", answer.Path, "a follow-up message after the update deferral")
	assert.Equal(t, "wait=true", answer.Query)
	assert.Equal(t, "approved", answer.Body["content"])
}

func TestDiscordInteractionInAThreadReachesTheActionWithTheThread(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("ok"))
	h.receive(t)
	h.api.gw.dispatch(t, "INTERACTION_CREATE", dcFixture(t, "interaction_command", map[string]any{
		"id": "1700000000000000003", "channel_id": dcThread,
		"channel": map[string]any{"id": dcThread, "type": 11, "parent_id": dcChannel},
	}))

	waitFor(t, "answer", func() bool { return len(h.api.deliveries()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, dcChannel, msg.Channel.ID)
	require.NotNil(t, msg.Thread)
	assert.Equal(t, dcThread, msg.Thread.ID)
	assert.Equal(t, msgtypes.ThreadTypeTopic, msg.Thread.Type)
}

func TestDiscordModalSubmissionIsRecordedNotRun(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("ok"))
	h.receive(t)
	h.api.gw.dispatch(t, "INTERACTION_CREATE", dcFixture(t, "interaction_component", map[string]any{
		"id": "1700000000000000004", "type": 5, "message": nil,
		"data": map[string]any{"custom_id": "feedback", "components": []any{}},
	}))
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", nil))

	waitFor(t, "marker", func() bool { return len(h.exec.calls()) == 1 })
	quiet()
	assert.Equal(t, []string{"hello in private"}, h.texts())
}

func TestDiscordInteractionsRespectAllowlists(t *testing.T) {
	svc := dcService()
	svc.Options["allowed_channels"] = dcDM
	h := newDiscordHarness(t, svc, replyWith("ok"))
	h.receive(t)
	h.api.gw.dispatch(t, "INTERACTION_CREATE", dcFixture(t, "interaction_command", nil))
	h.api.gw.dispatch(t, "INTERACTION_CREATE", dcFixture(t, "interaction_component", nil))
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", nil))

	waitFor(t, "all handled", func() bool { return len(h.outcomes()) == 3 })
	quiet()
	assert.Equal(t, []string{"hello in private"}, h.texts())
	for _, c := range h.api.deliveries() {
		assert.NotContains(t, c.Path, "webhooks/", "a refused interaction is not answered")
	}
}

func TestDiscordGuildAllowlistRefusesInteractionsWhoseGuildUmaDoesNotReport(t *testing.T) {
	svc := dcService()
	svc.Options["allowed_guilds"] = dcGuild
	h := newDiscordHarness(t, svc, replyWith("ok"))
	h.receive(t)
	h.api.gw.dispatch(t, "INTERACTION_CREATE", dcFixture(t, "interaction_command", nil))
	h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_guild_mention", nil))

	waitFor(t, "both handled", func() bool { return len(h.outcomes()) == 2 })
	quiet()
	assert.Equal(t, []string{"where is my order"}, h.texts(), "an interaction names no guild, so a guild allowlist fails closed")
}

// signingKey is a fresh application key pair: the public key as bound, hex.
func signingKey(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	return priv, hex.EncodeToString(pub)
}

func mustRequest(t *testing.T, body any, header map[string]string) *http.Request {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://placeholder.invalid/", bytes.NewReader(raw))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	return req
}

// signedInteraction is a request signed as Discord signs one: Ed25519 over the
// timestamp followed by the body.
func signedInteraction(t *testing.T, key ed25519.PrivateKey, body any) *http.Request {
	t.Helper()
	return signedAt(t, key, body, time.Now())
}

func signedAt(t *testing.T, key ed25519.PrivateKey, body any, at time.Time) *http.Request {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	stamp := strconv.FormatInt(at.Unix(), 10)
	sig := ed25519.Sign(key, append([]byte(stamp), raw...))
	return mustRequest(t, json.RawMessage(raw), map[string]string{
		"X-Signature-Ed25519": hex.EncodeToString(sig), "X-Signature-Timestamp": stamp,
	})
}

// doWebhook posts req's body and headers to the webhook url and returns the
// status; the response body is drained.
func doWebhook(t *testing.T, url string, req *http.Request) int {
	status, _ := doWebhookBody(t, url, req)
	return status
}

func doWebhookBody(t *testing.T, url string, req *http.Request) (int, string) {
	t.Helper()
	raw, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	out, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, bytes.NewReader(raw))
	require.NoError(t, err)
	out.Header = req.Header.Clone()
	resp, err := http.DefaultClient.Do(out)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(body))
}

func TestDiscordInteractionsEndpointRejectsRequestsWithoutAValidSignature(t *testing.T) {
	api := newFakeDiscord(t)
	key, public := signingKey(t)
	otherKey, _ := signingKey(t)
	h := newDiscordHarnessOn(t, api, dcInteractionsService(), replyWith("never"), func(c *Config) { c.Store = dcStoreFor(public) })
	require.False(t, h.bridge.Receives())

	cases := map[string]*http.Request{
		"no signature":      mustRequest(t, dcFixture(t, "interaction_command", nil), nil),
		"wrong key":         signedInteraction(t, otherKey, dcFixture(t, "interaction_command", nil)),
		"malformed":         mustRequest(t, map[string]any{"type": 1}, map[string]string{"X-Signature-Ed25519": "zz", "X-Signature-Timestamp": strconv.FormatInt(time.Now().Unix(), 10)}),
		"stale timestamp":   signedAt(t, key, dcFixture(t, "interaction_command", nil), time.Now().Add(-time.Hour)),
		"stale ping":        signedAt(t, key, map[string]any{"type": 1}, time.Now().Add(-time.Hour)),
		"no timestamp":      mustRequest(t, map[string]any{"type": 1}, map[string]string{"X-Signature-Ed25519": strings.Repeat("00", 64)}),
		"signed other body": tamper(t, signedInteraction(t, key, dcFixture(t, "interaction_command", nil))),
	}
	for name, req := range cases {
		assert.Equal(t, http.StatusUnauthorized, doWebhook(t, h.hook.URL, req), name)
	}
	quiet()
	assert.Empty(t, h.exec.calls(), "nothing unsigned reaches the action")
	assert.Empty(t, h.api.deliveries())
}

// tamper changes the body of a signed request, as a forger would.
func tamper(t *testing.T, req *http.Request) *http.Request {
	t.Helper()
	raw, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	req.Body = io.NopCloser(bytes.NewReader(bytes.Replace(raw, []byte("order-42"), []byte("order-43"), 1)))
	return req
}

func TestDiscordInteractionsEndpointAnswersPingThroughTheApsRoute(t *testing.T) {
	api := newFakeDiscord(t)
	key, public := signingKey(t)
	h := newDiscordHarnessOn(t, api, dcInteractionsService(), replyWith("never"), func(c *Config) { c.Store = dcStoreFor(public) })

	status, body := doWebhookBody(t, h.hook.URL, signedInteraction(t, key, map[string]any{"type": 1}))
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"type":1}`, body, "PONG")
	assert.Empty(t, h.exec.calls())
}

func TestDiscordInteractionsEndpointRunsSlashCommandsAndAnswersThemWithRespond(t *testing.T) {
	api := newFakeDiscord(t)
	key, public := signingKey(t)
	h := newDiscordHarnessOn(t, api, dcInteractionsService(), replyWith("posted"), func(c *Config) { c.Store = dcStoreFor(public) })

	status, body := doWebhookBody(t, h.hook.URL, signedInteraction(t, key, dcFixture(t, "interaction_command", nil)))
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"type":5}`, body, "acknowledged with the deferral inside Discord's three seconds")

	waitFor(t, "answer", func() bool { return len(h.api.deliveries()) == 1 })
	msg := h.exec.calls()[0].Message
	assert.Equal(t, `/status {"item":"order-42"}`, msg.Text)
	assert.Equal(t, dcChannel, msg.Channel.ID)
	answer := h.api.deliveries()[0]
	assert.Equal(t, http.MethodPatch, answer.Method)
	assert.Equal(t, "webhooks/"+dcApp+"/aW50ZXJhY3Rpb24tdG9rZW4tb25l/messages/@original", answer.Path)
	assert.Equal(t, "posted", answer.Body["content"])
	for _, c := range h.api.sent() {
		assert.NotEqual(t, "gateway/bot", c.Path, "no gateway is opened in this mode")
	}
}

func TestDiscordInteractionsEndpointRunsComponentPressesAndAnswersThemWithRespond(t *testing.T) {
	api := newFakeDiscord(t)
	key, public := signingKey(t)
	h := newDiscordHarnessOn(t, api, dcInteractionsService(), replyWith("approved"), func(c *Config) { c.Store = dcStoreFor(public) })

	status, body := doWebhookBody(t, h.hook.URL, signedInteraction(t, key, dcFixture(t, "interaction_component", nil)))
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"type":6}`, body, "a control on a message is acknowledged with an update deferral")

	waitFor(t, "answer", func() bool { return len(h.api.deliveries()) == 1 })
	assert.Equal(t, "approve:42", h.exec.calls()[0].Message.Text)
	answer := h.api.deliveries()[0]
	assert.Equal(t, http.MethodPost, answer.Method)
	assert.Equal(t, "webhooks/"+dcApp+"/aW50ZXJhY3Rpb24tdG9rZW4tdHdv", answer.Path)
	assert.Equal(t, "approved", answer.Body["content"])
}

func TestDiscordInteractionsServiceDoesNotReceiveAndNeedsItsPublicKey(t *testing.T) {
	api := newFakeDiscord(t)
	_, public := signingKey(t)
	h := newDiscordHarnessOn(t, api, dcInteractionsService(), replyWith("x"), func(c *Config) { c.Store = dcStoreFor(public) })
	assert.False(t, h.bridge.Receives())
	assert.Error(t, h.bridge.Receive(t.Context()), "an endpoint service has no receiver to run")

	for name, key := range map[string]string{"missing": "", "not hex": "not-hex-at-all", "short": "abcd"} {
		_, err := New(t.Context(), Config{
			Service: dcInteractionsService(), Router: stubRouter{}, Executor: &stubExecutor{fn: replyWith("x")},
			Store: dcStoreFor(key), HTTP: api, Options: api.options(), Host: &core.UmaHostConfig{},
		})
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), core.EnvDiscordPublicKey, name)
		assert.NotContains(t, err.Error(), "not-hex-at-all", "the value is never part of the error")
	}
}

func TestDiscordGatewayServiceDoesNotNeedThePublicKey(t *testing.T) {
	svc := dcService()
	assert.NotContains(t, svc.Env, core.EnvDiscordPublicKey)
	h := newDiscordHarness(t, svc, replyWith("ok"))
	assert.True(t, h.bridge.Receives())
	assert.Equal(t, msgtypes.IngressModePolling, h.bridge.ingressMode())
}

func TestDiscordBridgeNeedsTheBotToken(t *testing.T) {
	api := newFakeDiscord(t)
	_, err := New(t.Context(), Config{
		Service: dcService(), Router: stubRouter{}, Executor: &stubExecutor{fn: replyWith("x")},
		Store: func(string) (string, bool) { return "", false }, HTTP: api, Options: api.options(), Host: &core.UmaHostConfig{},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), core.EnvDiscordBotToken)
}

func TestDiscordProviderDeclaresOnlyTextReplies(t *testing.T) {
	h := newDiscordHarness(t, dcService(), replyWith("ok"))
	meta := (&provider{ingress: h.bridge.ingressMode(), entry: discordEntry}).Metadata()
	assert.Equal(t, []msgtypes.DeliveryMode{msgtypes.DeliveryModeText}, meta.DeliveryModes)
	assert.False(t, meta.SupportsAttachments)
	assert.False(t, meta.SupportsThreads)
}

// A Gateway connection is held open through the bridge's HTTP client: the
// default one must not carry an overall timeout, which would cap the
// connection and hide the upgraded body the dial needs.
func TestDiscordDefaultHTTPClientSetsNoOverallTimeout(t *testing.T) {
	assert.Zero(t, newHTTPClient(discordEntry).Timeout)
	assert.NotNil(t, newHTTPClient(discordEntry).CheckRedirect, "the bot token is never sent to a redirect")
	assert.Equal(t, 30*time.Second, newHTTPClient(slackEntry).Timeout, "other adapters keep their bound")
}

func TestDiscordMentionStripKeepsOtherMentions(t *testing.T) {
	cases := []struct{ in, want string }{
		{"<@" + dcBot + "> hello", "hello"},
		{"<@!" + dcBot + ">   hello", "hello"},
		{"<@" + dcUser + "> <@" + dcBot + "> hello", "<@" + dcUser + "> <@" + dcBot + "> hello"},
		{"hello <@" + dcBot + ">", "hello <@" + dcBot + ">"},
		{"  plain  ", "plain"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, stripLeadingDiscordMention(dcBot, tc.in), tc.in)
	}
	assert.Equal(t, "<@1> hi", stripLeadingDiscordMention("", "<@1> hi"), "without a bot user nothing is stripped")
}
