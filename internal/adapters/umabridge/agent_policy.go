package umabridge

import (
	"fmt"
	"regexp"
	"strings"

	"hop.top/aps/internal/core"
	msgtypes "hop.top/aps/internal/core/messenger"
	"hop.top/aps/internal/logging"
	"hop.top/uma/model"
)

// agentGate is the one policy for messages sent by other agents, applied to
// every chat adapter after the message is normalized and before the action
// runs. A sender is an agent when uma marks its author as a bot (or agent)
// contact, which each chat adapter does from what the platform says: Slack
// from bot_id or the bot_message subtype, Discord from a bot, system or
// webhook author, Telegram from is_bot, Teams from a "28:" account id or the
// role "bot". The agent's own messages are refused whatever the mode.
type agentGate struct {
	service string
	policy  core.AgentMessagePolicy
	// own are the sender ids that are this agent itself.
	own      []string
	names    []*regexp.Regexp
	hashtags map[string]bool
}

func newAgentGate(service string, policy core.AgentMessagePolicy, own []string) *agentGate {
	g := &agentGate{service: service, policy: policy, own: own, hashtags: map[string]bool{}}
	for _, name := range policy.Names {
		g.names = append(g.names, regexp.MustCompile(
			`(?i)(?:^|[^\p{L}\p{N}_])@`+regexp.QuoteMeta(name)+`(?:$|[^\p{L}\p{N}_-])`))
	}
	for _, tag := range policy.Topics.Hashtags {
		g.hashtags[strings.ToLower(strings.TrimLeft(strings.TrimSpace(tag), "#"))] = true
	}
	return g
}

// check returns nil when the message may run, and a sender-not-allowed
// refusal otherwise. kind is the contact kind of the author (message) or
// actor (interaction).
func (g *agentGate) check(kind string, msg *msgtypes.NormalizedMessage) error {
	if g == nil {
		return nil
	}
	if g.isOwn(msg) {
		return g.refuse("own message")
	}
	if kind != model.ContactKindBot && kind != model.ContactKindAgent {
		return nil
	}
	if g.allows(msg) {
		return nil
	}
	return g.refuse("mode " + g.policy.Mode)
}

func (g *agentGate) allows(msg *msgtypes.NormalizedMessage) bool {
	switch g.policy.Mode {
	case core.AgentMessagesAll:
		return true
	case core.AgentMessagesNone:
		return false
	case core.AgentMessagesTopics:
		return g.mentionsAgent(msg) || g.matchesTopic(msg)
	default:
		return g.mentionsAgent(msg)
	}
}

// refuse logs the refusal (the service and the reason, never the text) and
// returns the typed refusal the runtime classifies.
func (g *agentGate) refuse(reason string) error {
	logging.GetLogger().Debug("uma bridge: agent message not run", "service", g.service, "reason", reason)
	return msgtypes.ErrSenderNotAllowed(g.service, "agent message is not handled ("+reason+")") //nolint:wrapcheck // typed refusal the runtime classifies
}

func (g *agentGate) isOwn(msg *msgtypes.NormalizedMessage) bool {
	for _, own := range g.own {
		if own != "" && (msg.Sender.ID == own || msg.Sender.PlatformID == own) {
			return true
		}
	}
	return false
}

// botMentionedKeys are the metadata flags the chat adapters set from the
// platform's own mention of the bot user.
var botMentionedKeys = []string{
	"slack_bot_mentioned", "discord_bot_mentioned", "teams_bot_mentioned", "telegram_bot_mentioned",
}

// mentionsAgent reports whether the message mentions this agent: the
// platform's mention of the bot user, or @name in the text, name being the
// profile id or its display name, case-insensitive, as a whole word.
func (g *agentGate) mentionsAgent(msg *msgtypes.NormalizedMessage) bool {
	for _, key := range botMentionedKeys {
		if v, _ := msg.PlatformMetadata[key].(bool); v {
			return true
		}
	}
	for _, re := range g.names {
		if re.MatchString(msg.Text) {
			return true
		}
	}
	return false
}

// matchesTopic reports whether the message is in a topic of interest: a
// hashtag in the text, its channel (id or name), its thread (id) or its
// sender (platform user id, or agent name).
func (g *agentGate) matchesTopic(msg *msgtypes.NormalizedMessage) bool {
	t := g.policy.Topics
	if len(g.hashtags) > 0 {
		for _, tag := range hashtagsIn(msg.Text) {
			if g.hashtags[tag] {
				return true
			}
		}
	}
	return anyFold(t.Channels, "#", msg.Channel.ID, msg.Channel.Name, msg.Channel.PlatformID) ||
		(msg.Thread != nil && anyFold(t.Threads, "", msg.Thread.ID)) ||
		anyFold(t.Senders, "@", msg.Sender.ID, msg.Sender.Name, msg.Sender.PlatformHandle, msg.Sender.PlatformID)
}

// anyFold reports whether a listed entry (without its leading marker) equals,
// ignoring case, any of the values the message carries.
func anyFold(list []string, marker string, values ...string) bool {
	for _, entry := range list {
		entry = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(entry), marker))
		if entry == "" {
			continue
		}
		for _, v := range values {
			if v != "" && strings.EqualFold(entry, v) {
				return true
			}
		}
	}
	return false
}

var hashtagPattern = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_&])#([\p{L}\p{N}_][\p{L}\p{N}_-]*)`)

// hashtagsIn lists the hashtags of text, lower case, without the #. A tag is
// whole: #deploys-prod is not #deploys, and a # inside a word is no tag.
func hashtagsIn(text string) []string {
	found := hashtagPattern.FindAllStringSubmatch(text, -1)
	tags := make([]string, 0, len(found))
	for _, m := range found {
		tags = append(tags, strings.ToLower(strings.TrimRight(m[1], "-")))
	}
	return tags
}

// ownSenders are the sender ids of the agent itself on a chat adapter, from
// the service's options and bindings: the bot user of Slack and Discord, the
// bot of Telegram, the "28:" account of the Teams app. The adapters drop the
// bot's own messages before uma records them; this is the same rule held by
// the policy, which must hold whatever the adapter does.
func ownSenders(key model.TypeKey, options map[string]string, binding func(string) (string, bool)) []string {
	switch key { //nolint:exhaustive // only the chat adapters have an own sender
	case model.TypeSlackChat:
		return []string{strings.TrimSpace(options[core.OptionSlackBotUserID])}
	case model.TypeDiscordChat:
		return []string{strings.TrimSpace(options[core.OptionDiscordBotUserID])}
	case model.TypeTelegramMessages:
		token, _ := binding(core.EnvTelegramBotToken)
		if id, err := telegramBotID(options, token); err == nil {
			return []string{fmt.Sprint(id)}
		}
	case model.TypeMicrosoftTeams:
		if appID, ok := binding(core.EnvTeamsAppID); ok && strings.TrimSpace(appID) != "" {
			return []string{"28:" + strings.TrimSpace(appID)}
		}
	}
	return nil
}

// isChat reports whether the adapter is a chat adapter, the ones the policy
// applies to; mail and messaging adapters are not.
func isChat(key model.TypeKey) bool {
	switch key { //nolint:exhaustive // the four chat adapters
	case model.TypeSlackChat, model.TypeDiscordChat, model.TypeTelegramMessages, model.TypeMicrosoftTeams:
		return true
	}
	return false
}
