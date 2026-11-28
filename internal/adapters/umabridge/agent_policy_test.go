package umabridge

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"charm.land/log/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/uma/adapter/chat/telegram"
	"hop.top/uma/companions/bot"
	"hop.top/uma/model"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/aps/internal/logging"
)

// useAgentPolicy installs the policy every bridge built in the test resolves,
// as the profile's and the configuration's blocks would give it.
func useAgentPolicy(t *testing.T, mode string, topics core.AgentMessageTopics) {
	t.Helper()
	previous := core.LoadAgentMessagePolicy
	core.LoadAgentMessagePolicy = func(id string) (core.AgentMessagePolicy, error) {
		return core.AgentMessagePolicy{Mode: mode, Topics: topics, Names: []string{id, "Assistant Bot"}}, nil
	}
	t.Cleanup(func() { core.LoadAgentMessagePolicy = previous })
}

func gateFor(mode string, topics core.AgentMessageTopics, own ...string) *agentGate {
	return newAgentGate("svc", core.AgentMessagePolicy{
		Mode: mode, Topics: topics, Names: []string{"assistant", "Assistant Bot"},
	}, own)
}

func message(text string) *msgtypes.NormalizedMessage {
	return &msgtypes.NormalizedMessage{
		Text:             text,
		Sender:           msgtypes.Sender{ID: "U9", Name: "U9", PlatformHandle: "U9", PlatformID: "U9"},
		Channel:          msgtypes.Channel{ID: "C1", Name: "C1", PlatformID: "C1"},
		PlatformMetadata: map[string]any{},
	}
}

func TestAgentGateByMode(t *testing.T) {
	platformMention := message("hello")
	platformMention.PlatformMetadata["slack_bot_mentioned"] = true

	cases := []struct {
		name string
		mode string
		kind string
		msg  *msgtypes.NormalizedMessage
		run  bool
	}{
		{"mention: unaddressed bot", core.AgentMessagesMention, model.ContactKindBot, message("deploy done"), false},
		{"mention: platform mention", core.AgentMessagesMention, model.ContactKindBot, platformMention, true},
		{"mention: @id", core.AgentMessagesMention, model.ContactKindBot, message("hey @assistant look"), true},
		{"mention: @id upper case", core.AgentMessagesMention, model.ContactKindBot, message("@ASSISTANT look"), true},
		{"mention: @display name", core.AgentMessagesMention, model.ContactKindBot, message("ping @assistant bot, look"), true},
		{"mention: @display name with spaces", core.AgentMessagesMention, model.ContactKindBot, message("ping @Assistant Bot, look"), true},
		{"mention: @id at the end", core.AgentMessagesMention, model.ContactKindBot, message("look @assistant"), true},
		{"mention: @id before punctuation", core.AgentMessagesMention, model.ContactKindBot, message("look @assistant."), true},
		{"mention: longer name is another agent", core.AgentMessagesMention, model.ContactKindBot, message("look @assistants"), false},
		{"mention: hyphenated longer name", core.AgentMessagesMention, model.ContactKindBot, message("look @assistant-two"), false},
		{"mention: e-mail address is no mention", core.AgentMessagesMention, model.ContactKindBot, message("mail me.assistant@example.com"), false},
		{"mention: name without @", core.AgentMessagesMention, model.ContactKindBot, message("assistant look"), false},
		{"mention: agent kind", core.AgentMessagesMention, model.ContactKindAgent, message("deploy done"), false},
		{"none: platform mention", core.AgentMessagesNone, model.ContactKindBot, platformMention, false},
		{"none: @id", core.AgentMessagesNone, model.ContactKindBot, message("@assistant"), false},
		{"all: unaddressed bot", core.AgentMessagesAll, model.ContactKindBot, message("deploy done"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := gateFor(tc.mode, core.AgentMessageTopics{}).check(tc.kind, tc.msg)
			if tc.run {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.True(t, msgtypes.IsSenderNotAllowed(err), "got %v", err)
		})
	}
}

func TestAgentGateLeavesPeopleAlone(t *testing.T) {
	for _, mode := range []string{core.AgentMessagesMention, core.AgentMessagesNone, core.AgentMessagesAll, core.AgentMessagesTopics} {
		for _, kind := range []string{"", model.ContactKindPerson} {
			assert.NoError(t, gateFor(mode, core.AgentMessageTopics{}).check(kind, message("no mention at all")), "mode %s kind %q", mode, kind)
		}
	}
	assert.NoError(t, (*agentGate)(nil).check(model.ContactKindBot, message("x")), "no gate, no policy: mail and messaging adapters")
}

func TestAgentGateOwnMessageIsDroppedInEveryMode(t *testing.T) {
	for _, mode := range []string{core.AgentMessagesMention, core.AgentMessagesNone, core.AgentMessagesAll, core.AgentMessagesTopics} {
		for _, kind := range []string{"", model.ContactKindBot} {
			g := gateFor(mode, core.AgentMessageTopics{Senders: []string{"U9"}}, "U9")
			msg := message("@assistant it is me")
			msg.PlatformMetadata["slack_bot_mentioned"] = true
			err := g.check(kind, msg)
			require.Error(t, err, "mode %s kind %q", mode, kind)
			assert.True(t, msgtypes.IsSenderNotAllowed(err))
		}
	}
}

func TestAgentGateTopics(t *testing.T) {
	topics := core.AgentMessageTopics{
		Hashtags: []string{"deploys", "#Incidents"},
		Channels: []string{"C0123", "incidents"},
		Threads:  []string{"1700000000.000100"},
		Senders:  []string{"U456", "@agent-b"},
	}
	with := func(mutate func(*msgtypes.NormalizedMessage)) *msgtypes.NormalizedMessage {
		m := message("nothing of interest")
		mutate(m)
		return m
	}
	cases := []struct {
		name string
		msg  *msgtypes.NormalizedMessage
		run  bool
	}{
		{"nothing matches", message("nothing of interest"), false},
		{"hashtag", message("rolled out #deploys now"), true},
		{"hashtag upper case", message("rolled out #DEPLOYS now"), true},
		{"hashtag configured with #", message("sev1 #incidents"), true},
		{"hashtag at the start", message("#deploys finished"), true},
		{"hashtag before punctuation", message("done (#deploys)."), true},
		{"hashtag among others", message("#a #deploys #b"), true},
		{"longer tag is another tag", message("rolled out #deploys2"), false},
		{"hyphenated longer tag", message("rolled out #deploys-prod"), false},
		{"tag prefix is not the tag", message("rolled out #deploy"), false},
		{"hash inside a word", message("c#deploys"), false},
		{"word without hash", message("deploys happen"), false},
		{"channel id", with(func(m *msgtypes.NormalizedMessage) { m.Channel = msgtypes.Channel{ID: "C0123"} }), true},
		{"channel name", with(func(m *msgtypes.NormalizedMessage) { m.Channel = msgtypes.Channel{ID: "C9", Name: "Incidents"} }), true},
		{"channel platform id", with(func(m *msgtypes.NormalizedMessage) { m.Channel = msgtypes.Channel{ID: "x", PlatformID: "C0123"} }), true},
		{"other channel", with(func(m *msgtypes.NormalizedMessage) { m.Channel = msgtypes.Channel{ID: "C77", Name: "random"} }), false},
		{"thread id", with(func(m *msgtypes.NormalizedMessage) { m.Thread = &msgtypes.Thread{ID: "1700000000.000100"} }), true},
		{"other thread", with(func(m *msgtypes.NormalizedMessage) { m.Thread = &msgtypes.Thread{ID: "1700000000.000200"} }), false},
		{"no thread", with(func(m *msgtypes.NormalizedMessage) { m.Thread = nil }), false},
		{"sender id", with(func(m *msgtypes.NormalizedMessage) { m.Sender = msgtypes.Sender{ID: "U456"} }), true},
		{"sender agent name", with(func(m *msgtypes.NormalizedMessage) { m.Sender = msgtypes.Sender{ID: "B1", Name: "Agent-B"} }), true},
		{"sender handle", with(func(m *msgtypes.NormalizedMessage) { m.Sender = msgtypes.Sender{ID: "B1", PlatformHandle: "agent-b"} }), true},
		{"other sender", with(func(m *msgtypes.NormalizedMessage) { m.Sender = msgtypes.Sender{ID: "U457", Name: "agent-c"} }), false},
		{"mention still runs", message("@assistant status"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := gateFor(core.AgentMessagesTopics, topics).check(model.ContactKindBot, tc.msg)
			if tc.run {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}

	t.Run("topics outside topics mode do nothing", func(t *testing.T) {
		assert.Error(t, gateFor(core.AgentMessagesMention, topics).check(model.ContactKindBot, message("#deploys")))
		assert.Error(t, gateFor(core.AgentMessagesNone, topics).check(model.ContactKindBot, message("#deploys")))
	})
	t.Run("topics mode with no topics is mention", func(t *testing.T) {
		assert.Error(t, gateFor(core.AgentMessagesTopics, core.AgentMessageTopics{}).check(model.ContactKindBot, message("#deploys")))
		assert.NoError(t, gateFor(core.AgentMessagesTopics, core.AgentMessageTopics{}).check(model.ContactKindBot, message("@assistant")))
	})
}

func TestAgentGateRefusalIsLoggedAtDebugWithoutTheText(t *testing.T) {
	var buf bytes.Buffer
	logger := logging.NewLoggerTo(&buf)
	logger.SetLevel(log.DebugLevel)
	previous := logging.GetLogger()
	logging.SetLogger(logger)
	t.Cleanup(func() { logging.SetLogger(previous) })

	secret := "rotate the hunter2 credentials"
	require.Error(t, gateFor(core.AgentMessagesNone, core.AgentMessageTopics{}).check(model.ContactKindBot, message(secret)))
	out := buf.String()
	assert.Contains(t, out, "DEBU")
	assert.Contains(t, out, "service=svc")
	assert.Contains(t, out, "mode none")
	assert.NotContains(t, out, "hunter2")
	assert.NotContains(t, out, "rotate")
}

func TestAgentGateInteractionsFollowThePolicy(t *testing.T) {
	interaction := func(kind string, args string) *bot.Turn {
		return &bot.Turn{Interaction: &model.Interaction{
			Ref:     model.InteractionRef{ID: "i1"},
			Kind:    model.InteractionCommand,
			Command: "deploy", Arguments: args,
			Actor: model.Author{External: model.ExternalRef{ID: "1500"}, Kind: kind},
			Context: []model.ExternalRef{
				{Namespace: telegram.Namespace, Kind: model.RefKindRoom, ID: "-100123"},
			},
			External: []model.ExternalRef{
				{Namespace: model.ProviderMessageNamespace, Kind: model.RefKindInteraction, ID: "command:-100123:9"},
			},
		}}
	}
	run := func(mode, kind, args string) error {
		p := &provider{
			service: "tg", platform: "telegram", entry: telegramEntry, receiving: "7000001",
			agents: newAgentGate("tg", core.AgentMessagePolicy{Mode: mode, Names: []string{"assistant"}}, nil),
		}
		_, err := p.normalizeInteraction(&turnState{turn: interaction(kind, args)})
		return err
	}

	assert.NoError(t, run(core.AgentMessagesMention, model.ContactKindPerson, ""), "a person's command is not an agent message")
	assert.NoError(t, run(core.AgentMessagesNone, "", ""))
	assert.Error(t, run(core.AgentMessagesMention, model.ContactKindBot, ""), "an agent's command without a mention")
	assert.NoError(t, run(core.AgentMessagesMention, model.ContactKindBot, "@assistant now"), "an agent's command that names this agent")
	assert.Error(t, run(core.AgentMessagesNone, model.ContactKindBot, "@assistant now"))
	assert.NoError(t, run(core.AgentMessagesAll, model.ContactKindBot, ""))
	err := run(core.AgentMessagesMention, model.ContactKindBot, "")
	assert.True(t, msgtypes.IsSenderNotAllowed(err), "got %v", err)
}

// agentRig is one chat adapter's harness, driven the same way for every
// adapter: a bot sender or a person writes, and what the action ran for is
// read back.
type agentRig struct {
	name string
	// start builds and runs the bridge under the installed policy.
	start func(t *testing.T)
	// bot delivers a message from another agent. platform adds the platform's
	// own mention of this bot to it.
	bot func(t *testing.T, text string, platform bool)
	// human delivers a message from a person the service allows.
	human func(t *testing.T, text string)
	// own delivers a message the bot itself wrote.
	own func(t *testing.T, text string)
	// ran lists the texts the action ran for.
	ran func() []string
	// channel and sender are the channel and bot sender ids as aps carries
	// them.
	channel, sender string
}

var agentSeq int

func nextAgentSeq() int {
	agentSeq++
	return agentSeq
}

func agentRigs() []*agentRig {
	return []*agentRig{slackAgentRig(), discordAgentRig(), telegramAgentRig(), teamsAgentRig()}
}

func slackAgentRig() *agentRig {
	var h *slackHarness
	post := func(t *testing.T, ev map[string]any) {
		t.Helper()
		require.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody(fmt.Sprintf("EvA%05d", nextAgentSeq()), ev)))
	}
	return &agentRig{
		name:    "slack",
		channel: slackRoom, sender: "B0OTHER01",
		start: func(t *testing.T) { h = newSlackHarness(t, slackService(), replyWith("ok")) },
		bot: func(t *testing.T, text string, platform bool) {
			if platform {
				text = "<@" + slackBotUser + "> " + text
			}
			ev := slackMessage(text, slackTS(), map[string]any{"bot_id": "B0OTHER01", "subtype": "bot_message"})
			delete(ev, "user")
			post(t, ev)
		},
		human: func(t *testing.T, text string) { post(t, slackMessage(text, slackTS(), nil)) },
		own: func(t *testing.T, text string) {
			post(t, slackMessage(text, slackTS(), map[string]any{"user": slackBotUser}))
		},
		ran: func() []string { return ranTexts(h.harness) },
	}
}

func discordAgentRig() *agentRig {
	var h *dcHarness
	id := func() string { return strconv.Itoa(1510000000+nextAgentSeq()) + "00000000" }
	return &agentRig{
		name:    "discord",
		channel: dcDM, sender: dcOtherBot,
		start: func(t *testing.T) {
			h = newDiscordHarness(t, dcService(), replyWith("ok"))
			h.receive(t)
		},
		// The Gateway reports a guild message only when it mentions the bot,
		// so an agent message that mentions nobody can only come in a direct
		// channel.
		bot: func(t *testing.T, text string, platform bool) {
			if !platform {
				h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", map[string]any{
					"id": id(), "content": text, "author": map[string]any{"id": dcOtherBot, "username": "other-bot", "bot": true},
				}))
				return
			}
			h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_bot_author", map[string]any{
				"id": id(), "content": "<@" + dcBot + "> " + text,
				"mentions": []any{map[string]any{"id": dcBot, "username": "aps-bot", "bot": true}},
			}))
		},
		human: func(t *testing.T, text string) {
			h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", map[string]any{"id": id(), "content": text}))
		},
		own: func(t *testing.T, text string) {
			h.api.gw.dispatch(t, "MESSAGE_CREATE", dcFixture(t, "message_dm", map[string]any{
				"id": id(), "content": text, "author": map[string]any{"id": dcBot, "username": "aps-bot", "bot": true},
			}))
		},
		ran: func() []string { return ranTexts(h.harness) },
	}
}

func telegramAgentRig() *agentRig {
	var h *tgHarness
	const peerBot = int64(3300)
	return &agentRig{
		name:    "telegram",
		channel: strconv.FormatInt(tgGroup, 10), sender: strconv.FormatInt(peerBot, 10),
		start: func(t *testing.T) { h = newTelegramHarness(t, tgService(), replyWith("ok")) },
		bot: func(t *testing.T, text string, platform bool) {
			n := int64(nextAgentSeq())
			extra := map[string]any{"from": map[string]any{"id": peerBot, "is_bot": true, "first_name": "Peer"}}
			if platform {
				text = "@" + tgUsername + " " + text
				extra["entities"] = []map[string]any{{"type": "mention", "offset": 0, "length": len(tgUsername) + 1}}
			}
			h.deliver(t, tgMessage(1000+n, 1000+n, tgGroup, "supergroup", peerBot, text, extra))
		},
		human: func(t *testing.T, text string) {
			n := int64(nextAgentSeq())
			h.deliver(t, tgMessage(1000+n, 1000+n, tgChat, "private", tgUser, text, nil))
		},
		own: func(t *testing.T, text string) {
			n := int64(nextAgentSeq())
			h.deliver(t, tgMessage(1000+n, 1000+n, tgGroup, "supergroup", 7000001, text,
				map[string]any{"from": map[string]any{"id": 7000001, "is_bot": true, "first_name": "aps"}}))
		},
		ran: func() []string { return ranTexts(h.harness) },
	}
}

func teamsAgentRig() *agentRig {
	var h *harness
	var cloud *fakeTeamsCloud
	send := func(t *testing.T, text string, mutate func(map[string]any)) {
		t.Helper()
		raw := teamsActivity(cloud, func(a map[string]any) {
			a["id"] = strconv.Itoa(1700000010000 + nextAgentSeq())
			a["text"] = text
			delete(a, "entities")
			if mutate != nil {
				mutate(a)
			}
		})
		require.Equal(t, http.StatusOK, h.postTeams(t, raw, "Bearer "+cloud.token(t, nil, cloud.key)))
	}
	return &agentRig{
		name:    "teams",
		channel: teamsChannel, sender: "28:other-bot",
		start: func(t *testing.T) {
			cloud = newFakeTeamsCloud(t)
			svc := teamsService()
			delete(svc.Options, "allowed_numbers")
			h = teamsHarness(t, cloud, svc, secretStore())
		},
		bot: func(t *testing.T, text string, platform bool) {
			send(t, text, func(a map[string]any) {
				a["from"] = map[string]any{"id": "28:other-bot", "name": "Other", "role": "bot"}
				if platform {
					a["text"] = "<at>aps</at> " + text
					a["entities"] = []map[string]any{{"type": "mention", "mentioned": map[string]any{"id": "28:" + teamsAppID, "name": "aps"}, "text": "<at>aps</at>"}}
				}
			})
		},
		human: func(t *testing.T, text string) { send(t, text, nil) },
		own: func(t *testing.T, text string) {
			send(t, text, func(a map[string]any) {
				a["from"] = map[string]any{"id": "28:" + teamsAppID, "name": "aps", "role": "bot"}
			})
		},
		ran: func() []string { return ranTexts(h) },
	}
}

func ranTexts(h *harness) []string {
	calls := h.exec.calls()
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		out = append(out, c.Message.Text)
	}
	return out
}

// settle waits until a person's marker message has run, which every mode lets
// through, and then a little longer for what was refused to have run if it
// would.
func (r *agentRig) settle(t *testing.T) []string {
	t.Helper()
	r.human(t, "marker-"+strconv.Itoa(nextAgentSeq()))
	waitFor(t, "marker", func() bool {
		for _, text := range r.ran() {
			if strings.HasPrefix(text, "marker-") {
				return true
			}
		}
		return false
	})
	time.Sleep(300 * time.Millisecond)
	return r.ran()
}

func containsText(ran []string, word string) bool {
	for _, text := range ran {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

func forEachRig(t *testing.T, fn func(t *testing.T, r *agentRig)) {
	t.Helper()
	for _, r := range agentRigs() {
		t.Run(r.name, func(t *testing.T) { fn(t, r) })
	}
}

func TestAgentMessagesDefaultModeRunsOnlyThoseThatMentionTheAgent(t *testing.T) {
	useAgentPolicy(t, core.AgentMessagesMention, core.AgentMessageTopics{})
	forEachRig(t, func(t *testing.T, r *agentRig) {
		r.start(t)
		r.bot(t, "alphaunaddressed", false)
		r.bot(t, "bravoplatform", true)
		r.bot(t, "@assistant charlieid", false)
		r.bot(t, "@ASSISTANT BOT deltaname", false)
		r.bot(t, "@assistants echoother", false)
		r.human(t, "foxtrothuman")
		ran := r.settle(t)

		assert.False(t, containsText(ran, "alphaunaddressed"), "an agent message that mentions nobody is refused: %v", ran)
		assert.True(t, containsText(ran, "bravoplatform"), "the platform's mention runs: %v", ran)
		assert.True(t, containsText(ran, "charlieid"), "@profile id runs: %v", ran)
		assert.True(t, containsText(ran, "deltaname"), "@display name runs: %v", ran)
		assert.False(t, containsText(ran, "echoother"), "a name that only starts with the agent's is another agent: %v", ran)
		assert.True(t, containsText(ran, "foxtrothuman"), "a person is unaffected: %v", ran)
	})
}

func TestAgentMessagesNoneRunsNoAgentMessage(t *testing.T) {
	useAgentPolicy(t, core.AgentMessagesNone, core.AgentMessageTopics{})
	forEachRig(t, func(t *testing.T, r *agentRig) {
		r.start(t)
		r.bot(t, "alphaplatform", true)
		r.bot(t, "@assistant bravoid", false)
		r.human(t, "charliehuman")
		ran := r.settle(t)

		assert.False(t, containsText(ran, "alphaplatform"), "%v", ran)
		assert.False(t, containsText(ran, "bravoid"), "%v", ran)
		assert.True(t, containsText(ran, "charliehuman"), "a person is unaffected: %v", ran)
	})
}

func TestAgentMessagesAllRunsEveryAgentMessageButNotTheAgentsOwn(t *testing.T) {
	useAgentPolicy(t, core.AgentMessagesAll, core.AgentMessageTopics{})
	forEachRig(t, func(t *testing.T, r *agentRig) {
		r.start(t)
		r.bot(t, "alphaunaddressed", false)
		r.bot(t, "bravoplatform", true)
		r.own(t, "charlieown")
		r.human(t, "deltahuman")
		ran := r.settle(t)

		assert.True(t, containsText(ran, "alphaunaddressed"), "%v", ran)
		assert.True(t, containsText(ran, "bravoplatform"), "%v", ran)
		assert.False(t, containsText(ran, "charlieown"), "the agent's own message is never run: %v", ran)
		assert.True(t, containsText(ran, "deltahuman"), "%v", ran)
	})
}

func TestAgentMessagesTopicsRunWhatMentionsTheAgentOrMatchesATopic(t *testing.T) {
	cases := []struct {
		name   string
		topics func(r *agentRig) core.AgentMessageTopics
		// text is what the matching message says.
		text string
	}{
		{"hashtag", func(*agentRig) core.AgentMessageTopics { return core.AgentMessageTopics{Hashtags: []string{"deploys"}} }, "rolled out #deploys"},
		{"channel", func(r *agentRig) core.AgentMessageTopics {
			return core.AgentMessageTopics{Channels: []string{r.channel}}
		}, "plain words"},
		{"sender", func(r *agentRig) core.AgentMessageTopics { return core.AgentMessageTopics{Senders: []string{r.sender}} }, "plain words"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			forEachRig(t, func(t *testing.T, r *agentRig) {
				useAgentPolicy(t, core.AgentMessagesTopics, tc.topics(r))
				r.start(t)
				r.bot(t, tc.text+" matchword", false)
				r.bot(t, "bravoplatform", true)
				r.human(t, "charliehuman")
				ran := r.settle(t)

				assert.True(t, containsText(ran, "matchword"), "a message in a listed topic runs: %v", ran)
				assert.True(t, containsText(ran, "bravoplatform"), "a mention still runs in topics mode: %v", ran)
				assert.True(t, containsText(ran, "charliehuman"), "%v", ran)
			})
		})
	}

	t.Run("a message outside every topic is refused", func(t *testing.T) {
		forEachRig(t, func(t *testing.T, r *agentRig) {
			useAgentPolicy(t, core.AgentMessagesTopics, core.AgentMessageTopics{
				Hashtags: []string{"deploys"}, Channels: []string{"elsewhere"}, Senders: []string{"someone-else"}, Threads: []string{"nope"},
			})
			r.start(t)
			r.bot(t, "rolled out #deploys2 offtopic", false)
			ran := r.settle(t)
			assert.False(t, containsText(ran, "offtopic"), "%v", ran)
		})
	})
}

func TestAgentMessageRefusalIsASenderNotAllowedOutcome(t *testing.T) {
	useAgentPolicy(t, core.AgentMessagesMention, core.AgentMessageTopics{})
	h := newSlackHarness(t, slackService(), replyWith("ok"))
	ev := slackMessage("beep", slackTS(), map[string]any{"bot_id": "B0OTHER01", "subtype": "bot_message"})
	delete(ev, "user")
	require.Equal(t, http.StatusOK, h.postEvent(t, slackEventBody("EvR00001", ev)))

	h.handled(t)
	require.Error(t, h.outcomes()[0].err)
	assert.True(t, msgtypes.IsSenderNotAllowed(h.outcomes()[0].err), "got %v", h.outcomes()[0].err)
	assert.Contains(t, h.outcomes()[0].err.Error(), "mode mention")
	assert.NotContains(t, h.outcomes()[0].err.Error(), "beep")
	assert.Empty(t, h.exec.calls())
	assert.Empty(t, h.api.methods(), "nothing is sent for a refused agent message")
}

func TestAgentMessagePolicyOfAnInvalidBlockStopsTheServiceStarting(t *testing.T) {
	useDiskAgentPolicy(t)
	data := t.TempDir()
	t.Setenv("APS_DATA_PATH", data)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	writeProfileYAML(t, data, "assistant", "id: assistant\nmessaging:\n  agent_messages:\n    mode: sometimes\n")

	_, err := New(t.Context(), Config{
		Service: slackService(), Router: stubRouter{}, Executor: &stubExecutor{fn: replyWith("ok")},
		Store: slackStore, HTTP: &fakeSlackAPI{},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "messaging.agent_messages.mode")
	assert.Contains(t, err.Error(), "slack-uma")
}

// The profile, then the aps configuration, then the default, through the
// files a service reads at start.
func TestAgentMessagePolicyPrecedenceReachesTheBridge(t *testing.T) {
	useDiskAgentPolicy(t)
	data, cfgHome := t.TempDir(), t.TempDir()
	t.Setenv("APS_DATA_PATH", data)
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	t.Chdir(t.TempDir())

	cases := []struct {
		name    string
		config  string
		profile string
		// bravo is whether an agent message that mentions nobody runs.
		runs bool
	}{
		{"default is mention", "", "id: assistant\n", false},
		{"config over default", "messaging:\n  agent_messages:\n    mode: all\n", "id: assistant\n", true},
		{"profile over config", "messaging:\n  agent_messages:\n    mode: all\n", "id: assistant\nmessaging:\n  agent_messages:\n    mode: none\n", false},
		{"profile over default", "", "id: assistant\nmessaging:\n  agent_messages:\n    mode: all\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeConfigYAML(t, cfgHome, tc.config)
			writeProfileYAML(t, data, "assistant", tc.profile)
			rig := slackAgentRig()
			rig.start(t)
			rig.bot(t, "unaddressedword", false)
			ran := rig.settle(t)
			assert.Equal(t, tc.runs, containsText(ran, "unaddressedword"), "%v", ran)
		})
	}
}

func writeProfileYAML(t *testing.T, data, id, doc string) {
	t.Helper()
	dir := filepath.Join(data, "profiles", id)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "profile.yaml"), []byte(doc), 0o644))
}

func writeConfigYAML(t *testing.T, cfgHome, doc string) {
	t.Helper()
	dir := filepath.Join(cfgHome, "aps")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(doc), 0o644))
}
